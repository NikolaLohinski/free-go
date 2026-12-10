package client

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"iter"
	"mime"
	"net/http"
	"net/url"
	"strings"

	"github.com/nikolalohinski/free-go/types"
)

const (
	pathNotFoundCode        = "path_not_found"
	destinationConflictCode = "destination_conflict"
)

func (c *client) GetFileInfo(ctx context.Context, path string) (types.FileInfo, error) {
	base64Path := base64.StdEncoding.EncodeToString([]byte(path))

	response, err := c.get(ctx, "fs/info/"+base64Path, c.withSession(ctx))
	if err != nil {
		if response != nil && response.ErrorCode == pathNotFoundCode {
			return types.FileInfo{}, ErrPathNotFound
		}

		return types.FileInfo{}, fmt.Errorf("failed to GET fs/info/%s endpoint: %w", base64Path, err)
	}

	result := types.FileInfo{}
	if response.Result != nil {
		if err = c.fromGenericResponse(response, &result); err != nil {
			return types.FileInfo{}, fmt.Errorf("failed to get file info from generic response: %w", err)
		}
	}

	return result, nil
}

func (c *client) RemoveFiles(ctx context.Context, paths []string) (task types.FileSystemTask, err error) {
	files := make([]types.Base64Path, len(paths))
	for i, p := range paths {
		files[i] = types.Base64Path(p)
	}

	response, err := c.post(ctx, "fs/rm/", map[string]interface{}{"files": files}, c.withSession(ctx))
	if err != nil {
		return task, fmt.Errorf("failed to POST to fs/rm/ endpoint: %w", err)
	}

	if err = c.fromGenericResponse(response, &task); err != nil {
		return task, fmt.Errorf("failed to get a filesystem task from a generic response: %w", err)
	}

	return task, nil
}

// fileListPage is one page of a directory listing (GET /fs/ls/{path}). Since Freebox OS
// API v15 the listing is a paginated object rather than a bare array of files.
type fileListPage struct {
	// Entries are decoded through pointers so a null entry is told apart from an empty object.
	Entries []*types.FileInfo `json:"entries"`
	// Cursor is the opaque value to request the next page with. The last page
	// carries none: the field is then absent, empty or JSON null, and all three
	// decode to the empty string below.
	Cursor string `json:"cursor"`
}

func (c *client) ListFiles(ctx context.Context, path string) iter.Seq2[types.FileInfo, error] {
	return func(yield func(types.FileInfo, error) bool) {
		cursor := ""
		// requested holds every cursor already sent, so a server that hands one back again cannot loop forever.
		requested := map[string]bool{cursor: true}

		for {
			if err := ctx.Err(); err != nil {
				yield(types.FileInfo{}, fmt.Errorf("stopped listing the files at %q: %w", path, err))

				return
			}

			page, err := c.listFilesPage(ctx, path, cursor)
			if err != nil {
				yield(types.FileInfo{}, err)

				return
			}

			for _, entry := range page.Entries {
				// The Freebox v16.1 fs/ls endpoint answers with the directory
				// itself and with its parent as ordinary entries: they are not
				// files of the listing, so they are never yielded. A dotfile
				// such as ".thumbs" is a real entry and stays.
				if entry.Name == "." || entry.Name == ".." {
					continue
				}

				if !yield(*entry, nil) {
					return
				}
			}

			// An absent, empty or null cursor all mean the listing is complete.
			if page.Cursor == "" {
				return
			}

			if requested[page.Cursor] {
				yield(types.FileInfo{}, fmt.Errorf(
					"received the already requested cursor %q again in the files listed at %q", page.Cursor, path,
				))

				return
			}

			cursor = page.Cursor
			requested[cursor] = true
		}
	}
}

func (c *client) listFilesPage(ctx context.Context, path, cursor string) (page fileListPage, err error) {
	endpoint := "fs/ls/" + base64.StdEncoding.EncodeToString([]byte(path))
	if cursor != "" {
		endpoint += "?" + url.Values{"cursor": {cursor}}.Encode()
	}

	response, err := c.get(ctx, endpoint, c.withSession(ctx))
	if err != nil {
		if response != nil && response.ErrorCode == pathNotFoundCode {
			return page, ErrPathNotFound
		}

		return page, fmt.Errorf("failed to GET %q endpoint: %w", endpoint, err)
	}

	if err = c.fromGenericResponse(response, &page); err != nil {
		var typeErr *json.UnmarshalTypeError
		if errors.As(err, &typeErr) {
			return page, fmt.Errorf(
				"received a JSON %q at %q in the files listed at %q, want an object with an entries array of files: %w",
				typeErr.Value, typeErr.Field, path, err,
			)
		}

		return page, fmt.Errorf("failed to get a list of files from a generic response: %w", err)
	}

	// encoding/json leaves Entries nil only when it is missing or null; [] decodes to an empty slice.
	if page.Entries == nil {
		return page, fmt.Errorf("received no entries array in the files listed at %q", path)
	}

	for index, entry := range page.Entries {
		if entry == nil {
			return page, fmt.Errorf(
				"received a JSON %q at %q in the files listed at %q, want an object with an entries array of files",
				"null", fmt.Sprintf("entries.%d", index), path,
			)
		}
	}

	return page, nil
}

func (c *client) UpdateFileSystemTask(ctx context.Context, identifier int64, payload types.FileSytemTaskUpdate) (task types.FileSystemTask, err error) {
	response, err := c.put(ctx, fmt.Sprintf("fs/tasks/%d", identifier), payload, c.withSession(ctx))
	if err != nil {
		return task, fmt.Errorf("failed to GET fs/tasks/%d endpoint: %w", identifier, err)
	}

	if err = c.fromGenericResponse(response, &task); err != nil {
		return task, fmt.Errorf("failed to get a filesystem task from a generic response: %w", err)
	}

	return task, nil
}

func (c *client) ListFileSystemTasks(ctx context.Context) (task []types.FileSystemTask, err error) {
	response, err := c.get(ctx, "fs/tasks/", c.withSession(ctx))
	if err != nil {
		return task, fmt.Errorf("failed to GET fs/tasks/ endpoint: %w", err)
	}

	if response.Result == nil {
		return
	}

	if err = c.fromGenericResponse(response, &task); err != nil {
		return task, fmt.Errorf("failed to get a list of filesystem tasks from a generic response: %w", err)
	}

	return task, nil
}

func (c *client) GetFileSystemTask(ctx context.Context, identifier int64) (task types.FileSystemTask, err error) {
	response, err := c.get(ctx, fmt.Sprintf("fs/tasks/%d", identifier), c.withSession(ctx))
	if err != nil {
		if response != nil {
			// The invalid_id code is returned when the task ID is not found
			if response.ErrorCode == codeTaskNotFound || response.ErrorCode == string(types.FileTaskErrorInvalidID) {
				return task, ErrTaskNotFound
			}
		}

		return task, fmt.Errorf("failed to GET fs/tasks/%d endpoint: %w", identifier, err)
	}

	if err = c.fromGenericResponse(response, &task); err != nil {
		return task, fmt.Errorf("failed to get a filesystem task from a generic response: %w", err)
	}

	return task, nil
}

func (c *client) DeleteFileSystemTask(ctx context.Context, identifier int64) error {
	response, err := c.delete(ctx, fmt.Sprintf("fs/tasks/%d", identifier), c.withSession(ctx))
	if err != nil {
		if response != nil && response.ErrorCode == codeTaskNotFound {
			return ErrTaskNotFound
		}

		return fmt.Errorf("failed to DELETE fs/tasks/%d endpoint: %w", identifier, err)
	}

	return nil
}

// MoveFiles moves files from source to destination.
func (c *client) MoveFiles(ctx context.Context, source []string, destination string, mode types.FileMoveMode) (result types.FileSystemTask, err error) {
	files := make([]types.Base64Path, len(source))
	for i, p := range source {
		files[i] = types.Base64Path(p)
	}

	response, err := c.post(ctx, "fs/mv/", map[string]interface{}{
		"files": files,
		"dst":   types.Base64Path(destination),
		"mode":  mode,
	}, c.withSession(ctx))
	if err != nil {
		if response != nil && response.ErrorCode == destinationConflictCode {
			return result, ErrDestinationConflict
		}

		return result, fmt.Errorf("failed to POST to fs/mv/ endpoint: %w", err)
	}

	if err = c.fromGenericResponse(response, &result); err != nil {
		return result, fmt.Errorf("failed to get a base64 string from a generic response: %w", err)
	}

	return result, nil
}

func (c *client) CopyFiles(ctx context.Context, sources []string, destination string, mode types.FileCopyMode) (task types.FileSystemTask, err error) {
	files := make([]types.Base64Path, len(sources))
	for i, p := range sources {
		files[i] = types.Base64Path(p)
	}

	response, err := c.post(ctx, "fs/cp/", map[string]interface{}{
		"files": files,
		"dst":   types.Base64Path(destination),
		"mode":  mode,
	}, c.withSession(ctx))
	if err != nil {
		return task, fmt.Errorf("failed to POST to fs/cp/ endpoint: %w", err)
	}

	if err = c.fromGenericResponse(response, &task); err != nil {
		return task, fmt.Errorf("failed to get a filesystem task from a generic response: %w", err)
	}

	return task, nil
}

func (c *client) CreateDirectory(ctx context.Context, parent, name string) (string, error) {
	response, err := c.post(ctx, "fs/mkdir/", map[string]interface{}{
		"parent":  types.Base64Path(parent),
		"dirname": name,
	}, c.withSession(ctx))
	if err != nil {
		if response != nil && response.ErrorCode == destinationConflictCode {
			return "", ErrDestinationConflict
		}

		return "", fmt.Errorf("failed to POST to fs/mkdir/ endpoint: %w", err)
	}

	var result types.Base64Path
	if err = c.fromGenericResponse(response, &result); err != nil {
		return "", fmt.Errorf("failed to get a base64 string from a generic response: %w", err)
	}

	return string(result), nil
}

func (c *client) AddHashFileTask(ctx context.Context, payload types.HashPayload) (task types.FileSystemTask, err error) {
	response, err := c.post(ctx, "fs/hash/", payload, c.withSession(ctx))
	if err != nil {
		return task, fmt.Errorf("failed to POST to fs/hash/ endpoint: %w", err)
	}

	if err = c.fromGenericResponse(response, &task); err != nil {
		return task, fmt.Errorf("failed to get a filesystem task from a generic response: %w", err)
	}

	return task, nil
}

func (c *client) GetHashResult(ctx context.Context, identifier int64) (result string, err error) {
	response, err := c.get(ctx, fmt.Sprintf("fs/tasks/%d/hash/", identifier), c.withSession(ctx))
	if err != nil {
		return result, fmt.Errorf("failed to GET fs/tasks/%d/hash endpoint: %w", identifier, err)
	}

	if err = c.fromGenericResponse(response, &result); err != nil {
		return result, fmt.Errorf("failed to get a hash result from a generic response: %w", err)
	}

	return result, nil
}

func (c *client) GetFile(ctx context.Context, path string) (result types.File, err error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, fmt.Sprintf("%s/dl/%s", c.base, base64.StdEncoding.EncodeToString([]byte(path))), nil)
	if err != nil {
		return result, fmt.Errorf("failed to forge new request: %w", err)
	}

	if err := c.withSession(ctx)(request); err != nil {
		return result, fmt.Errorf("failed to apply option to request: %w", err)
	}

	httpResponse, err := c.httpClient.Do(request)
	if err != nil {
		return result, fmt.Errorf("failed to perform request: %w", err)
	}

	if httpResponse.StatusCode != http.StatusOK {
		content, err := io.ReadAll(httpResponse.Body)
		if err != nil {
			return result, errors.Join(
				fmt.Errorf("failed with status '%d'", httpResponse.StatusCode),
				fmt.Errorf("failed to read response body: %w", err),
			)
		}

		return result, fmt.Errorf("failed with status '%d': server returned '%s'", httpResponse.StatusCode, content)
	}

	mediatype := ""
	if contentType := httpResponse.Header.Get("Content-Type"); contentType != "" {
		mediatype, _, err = mime.ParseMediaType(contentType)
		if err != nil {
			return result, fmt.Errorf("failed to parse media type: %w", err)
		}
	}

	var filename string

	if contentDisposition := httpResponse.Header.Get("Content-Disposition"); contentDisposition != "" {
		_, params, err := mime.ParseMediaType(contentDisposition)
		if err != nil {
			return result, fmt.Errorf("failed to parse media type: %w", err)
		}

		filename = params["filename"]
	}

	return types.File{
		ContentType: mediatype,
		FileName:    filename,
		Content:     bufio.NewReader(httpResponse.Body),
	}, nil
}

func (c *client) ExtractFile(ctx context.Context, payload types.ExtractFilePayload) (types.FileSystemTask, error) {
	if !strings.HasPrefix(string(payload.Src), "/") {
		payload.Src = types.Base64Path("/" + payload.Src)
	}
	if !strings.HasPrefix(string(payload.Dst), "/") {
		payload.Dst = types.Base64Path("/" + payload.Dst)
	}
	response, err := c.post(ctx, "fs/extract/", payload, c.withSession(ctx))
	if err != nil {
		return types.FileSystemTask{}, fmt.Errorf("failed to POST to fs/extract/ endpoint: %w", err)
	}

	var result types.FileSystemTask
	if err := c.fromGenericResponse(response, &result); err != nil {
		return types.FileSystemTask{}, fmt.Errorf("failed to get a filesystem task from a generic response: %w", err)
	}

	return result, nil
}
