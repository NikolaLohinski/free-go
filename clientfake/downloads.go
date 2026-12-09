package clientfake

import (
	"context"
	"encoding/hex"
	"errors"
	"net/url"
	goPath "path"
	"reflect"
	"sort"
	"strings"
	"time"

	"github.com/nikolalohinski/free-go/client"
	"github.com/nikolalohinski/free-go/types"
)

const (
	downloadCompleteBasisPoints = 10000
	hashSpecPartCount           = 2
)

type downloadEntry struct {
	task     types.DownloadTask
	fileKeys []string
}

func cloneReflectSlice(val reflect.Value) reflect.Value {
	if val.IsNil() {
		return reflect.Zero(val.Type())
	}

	out := reflect.MakeSlice(val.Type(), val.Len(), val.Len())

	for idx := range val.Len() {
		out.Index(idx).Set(cloneReflectValue(val.Index(idx)))
	}

	return out
}

func cloneReflectMap(val reflect.Value) reflect.Value {
	if val.IsNil() {
		return reflect.Zero(val.Type())
	}

	out := reflect.MakeMapWithSize(val.Type(), val.Len())

	iter := val.MapRange()
	for iter.Next() {
		out.SetMapIndex(cloneReflectValue(iter.Key()), cloneReflectValue(iter.Value()))
	}

	return out
}

func resolveSettableField(root reflect.Value, index []int) (reflect.Value, bool) {
	cur := root

	for _, step := range index[:len(index)-1] {
		cur = cur.Field(step)
		if cur.Kind() == reflect.Pointer {
			return reflect.Value{}, false
		}
	}

	leaf := cur.Field(index[len(index)-1])
	if !leaf.CanSet() {
		return reflect.Value{}, false
	}

	return leaf, true
}

func cloneReflectStruct(val reflect.Value) reflect.Value {
	out := reflect.New(val.Type()).Elem()
	out.Set(val)

	for _, field := range reflect.VisibleFields(val.Type()) {
		if field.Anonymous && field.Type.Kind() == reflect.Struct {
			continue
		}

		dstField, ok := resolveSettableField(out, field.Index)
		if ok {
			dstField.Set(cloneReflectValue(val.FieldByIndex(field.Index)))
		}
	}

	return out
}

func cloneReflectArray(val reflect.Value) reflect.Value {
	out := reflect.New(val.Type()).Elem()

	for idx := range val.Len() {
		out.Index(idx).Set(cloneReflectValue(val.Index(idx)))
	}

	return out
}

func cloneReflectPointer(val reflect.Value) reflect.Value {
	if val.IsNil() {
		return reflect.Zero(val.Type())
	}

	out := reflect.New(val.Type().Elem())
	out.Elem().Set(cloneReflectValue(val.Elem()))

	return out.Convert(val.Type())
}

func cloneReflectInterface(val reflect.Value) reflect.Value {
	if val.IsNil() {
		return reflect.Zero(val.Type())
	}

	return cloneReflectValue(val.Elem())
}

func cloneReflectValue(val reflect.Value) reflect.Value {
	if !val.IsValid() {
		return val
	}

	//nolint:exhaustive // Only composite kinds can hold mutable references.
	switch val.Kind() {
	case reflect.Slice:
		return cloneReflectSlice(val)
	case reflect.Map:
		return cloneReflectMap(val)
	case reflect.Pointer:
		return cloneReflectPointer(val)
	case reflect.Array:
		return cloneReflectArray(val)
	case reflect.Interface:
		return cloneReflectInterface(val)
	case reflect.Struct:
		return cloneReflectStruct(val)
	default:
		return val
	}
}

func cloneBlockListSources(value any) any {
	if value == nil {
		return nil
	}

	return cloneReflectValue(reflect.ValueOf(value)).Interface()
}

func cloneDownloadConfig(cfg types.DownloadConfiguration) types.DownloadConfiguration {
	out := cfg
	if cfg.Throttling.Schedule != nil {
		out.Throttling.Schedule = make([]types.DlThrottlingMode, len(cfg.Throttling.Schedule))
		copy(out.Throttling.Schedule, cfg.Throttling.Schedule)
	}

	out.BlockList.Sources = cloneBlockListSources(cfg.BlockList.Sources)

	return out
}

// GetDownloadConfiguration returns the current download configuration.
func (f *Fake) GetDownloadConfiguration(ctx context.Context) (types.DownloadConfiguration, error) {
	if err := f.checkError(ctx, "GetDownloadConfiguration"); err != nil {
		return types.DownloadConfiguration{}, err
	}

	f.mu.RLock()
	defer f.mu.RUnlock()

	return cloneDownloadConfig(f.downloadConfig), nil
}

// UpdateDownloadConfiguration replaces the stored download configuration and
// returns the updated value.
func (f *Fake) UpdateDownloadConfiguration(
	ctx context.Context,
	payload types.DownloadConfiguration,
) (types.DownloadConfiguration, error) {
	if err := f.checkError(ctx, "UpdateDownloadConfiguration"); err != nil {
		return types.DownloadConfiguration{}, err
	}

	f.mu.Lock()
	defer f.mu.Unlock()

	f.downloadConfig = cloneDownloadConfig(payload)

	return cloneDownloadConfig(f.downloadConfig), nil
}

// ListDownloadTasks returns all download tasks sorted by ID.
func (f *Fake) ListDownloadTasks(ctx context.Context) ([]types.DownloadTask, error) {
	if err := f.checkError(ctx, "ListDownloadTasks"); err != nil {
		return nil, err
	}

	f.mu.RLock()
	defer f.mu.RUnlock()

	ids := make([]int64, 0, len(f.downloadTasks))
	for id := range f.downloadTasks {
		ids = append(ids, id)
	}

	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })

	result := make([]types.DownloadTask, 0, len(ids))
	for _, id := range ids {
		result = append(result, f.downloadTasks[id].task)
	}

	return result, nil
}

// GetDownloadTask returns the download task for identifier, or
// client.ErrTaskNotFound if it does not exist.
func (f *Fake) GetDownloadTask(ctx context.Context, identifier int64) (types.DownloadTask, error) {
	if err := f.checkError(ctx, "GetDownloadTask"); err != nil {
		return types.DownloadTask{}, err
	}

	f.mu.RLock()
	defer f.mu.RUnlock()

	entry, ok := f.downloadTasks[identifier]
	if !ok {
		return types.DownloadTask{}, client.ErrTaskNotFound
	}

	return entry.task, nil
}

func validateDownloadRequest(request types.DownloadRequest) error {
	if request.Filename != "" {
		if len(request.DownloadURLs) > 1 {
			return errors.New("can not set filename with more than one download URL")
		}

		if request.Recursive {
			return errors.New("can not set filename with a recursive download")
		}
	}

	if request.Hash != "" {
		if len(request.DownloadURLs) > 1 {
			return errors.New("can not set hash with more than one download URL")
		}

		if request.Recursive {
			return errors.New("can not set hash with a recursive download")
		}
	}

	return nil
}

// AddDownloadTask validates request, resolves URL content from seeded data
// (or deterministic fallback bytes), verifies optional checksums, writes the
// resulting file(s) into the in-memory filesystem, and records a DownloadTask.
func (f *Fake) AddDownloadTask(ctx context.Context, request types.DownloadRequest) (int64, error) {
	if err := f.checkError(ctx, "AddDownloadTask"); err != nil {
		return 0, err
	}

	if err := validateDownloadRequest(request); err != nil {
		return 0, err
	}

	f.mu.Lock()
	defer f.mu.Unlock()

	downloadDir := request.DownloadDirectory
	if downloadDir == "" {
		downloadDir = string(f.downloadConfig.DownloadDir)
	}

	now := f.now().UTC()
	f.nextDownloadID++
	taskID := f.nextDownloadID

	if len(request.DownloadURLs) == 0 {
		f.recordFailedDownloadLocked(types.DownloadTask{
			ID:                taskID,
			Name:              request.Filename,
			Error:             types.DownloadTaskErrorInvalidURL,
			CreatedTimestamp:  types.Timestamp{Time: now},
			DownloadDirectory: types.Base64Path(downloadDir),
		})

		return taskID, nil
	}

	f.executeDownloadLocked(taskID, request, downloadDir, now)

	return taskID, nil
}

func (f *Fake) recordFailedDownloadLocked(task types.DownloadTask) {
	task.Type = types.DownloadTaskTypeHTTP
	task.Status = types.DownloadTaskStatusError
	task.IOPriority = types.DownloadTaskIOPriorityNormal
	f.downloadTasks[task.ID] = &downloadEntry{task: task}
}

func (f *Fake) downloadSingleURLLocked(
	rawURL, downloadDir string,
	request types.DownloadRequest,
) (fileKey, filename string, size int64, ok bool) {
	content, seeded := f.downloadURLData[rawURL]
	if !seeded {
		content = []byte("fake-download-content:" + rawURL)
	}

	urlHashes := f.downloadURLHashes[rawURL]

	filename = request.Filename
	if filename == "" {
		filename = filenameFromURL(rawURL)
	}

	if request.Hash != "" && !verifyDownloadHash(request.Hash, content, urlHashes) {
		return "", filename, int64(len(content)), false
	}

	fileKey = joinFSKey(downloadDir, filename)
	f.writeFileLocked(fileKey, content, detectContentType(filename))

	if len(urlHashes) > 0 {
		f.fsEntries[fileKey].hashes = cloneHashes(urlHashes)
	}

	return fileKey, filename, int64(len(content)), true
}

func (f *Fake) executeDownloadLocked(
	taskID int64,
	request types.DownloadRequest,
	downloadDir string,
	now time.Time,
) {
	var totalSize int64

	fileKeys := make([]string, 0, len(request.DownloadURLs))
	taskName := request.Filename

	for _, rawURL := range request.DownloadURLs {
		fileKey, filename, size, ok := f.downloadSingleURLLocked(rawURL, downloadDir, request)
		if taskName == "" {
			taskName = filename
		}

		if !ok {
			f.recordFailedDownloadLocked(types.DownloadTask{
				ID:                taskID,
				Name:              taskName,
				SizeBytes:         size,
				Error:             types.DownloadTaskErrorBadHash,
				CreatedTimestamp:  types.Timestamp{Time: now},
				DownloadDirectory: types.Base64Path(downloadDir),
			})

			return
		}

		fileKeys = append(fileKeys, fileKey)
		totalSize += size
	}

	f.downloadTasks[taskID] = &downloadEntry{
		task: types.DownloadTask{
			ID:                 taskID,
			Type:               types.DownloadTaskTypeHTTP,
			Name:               taskName,
			Status:             types.DownloadTaskStatusDone,
			IOPriority:         types.DownloadTaskIOPriorityNormal,
			SizeBytes:          totalSize,
			ReceivedBytes:      totalSize,
			ReceivedPercentage: downloadCompleteBasisPoints,
			Error:              types.DownloadTaskErrorNone,
			CreatedTimestamp:   types.Timestamp{Time: now},
			DownloadDirectory:  types.Base64Path(downloadDir),
			ArchivePassword:    request.ArchivePassword,
		},
		fileKeys: fileKeys,
	}
}

// UpdateDownloadTask updates status and/or IO priority of a download task, or
// returns client.ErrTaskNotFound if it does not exist.
func (f *Fake) UpdateDownloadTask(
	ctx context.Context,
	identifier int64,
	payload types.DownloadTaskUpdate,
) error {
	if err := f.checkError(ctx, "UpdateDownloadTask"); err != nil {
		return err
	}

	f.mu.Lock()
	defer f.mu.Unlock()

	entry, ok := f.downloadTasks[identifier]
	if !ok {
		return client.ErrTaskNotFound
	}

	if payload.Status != "" {
		entry.task.Status = payload.Status
	}

	if payload.IOPriority != "" {
		entry.task.IOPriority = payload.IOPriority
	}

	return nil
}

// DeleteDownloadTask removes the download task record while keeping downloaded
// files on disk. Returns client.ErrTaskNotFound if the task does not exist.
func (f *Fake) DeleteDownloadTask(ctx context.Context, identifier int64) error {
	if err := f.checkError(ctx, "DeleteDownloadTask"); err != nil {
		return err
	}

	f.mu.Lock()
	defer f.mu.Unlock()

	if _, ok := f.downloadTasks[identifier]; !ok {
		return client.ErrTaskNotFound
	}

	delete(f.downloadTasks, identifier)

	return nil
}

// EraseDownloadTask removes both the download task record and any files it
// wrote to the in-memory filesystem. Returns client.ErrTaskNotFound if the task
// does not exist.
func (f *Fake) EraseDownloadTask(ctx context.Context, identifier int64) error {
	if err := f.checkError(ctx, "EraseDownloadTask"); err != nil {
		return err
	}

	f.mu.Lock()
	defer f.mu.Unlock()

	entry, ok := f.downloadTasks[identifier]
	if !ok {
		return client.ErrTaskNotFound
	}

	for _, key := range entry.fileKeys {
		f.removePathLocked(key)
	}

	delete(f.downloadTasks, identifier)

	return nil
}

func filenameFromURL(rawURL string) string {
	parsed, err := url.Parse(rawURL)
	if err == nil && parsed.Path != "" {
		base := goPath.Base(parsed.Path)
		if base != "" && base != "/" && base != "." {
			return base
		}
	}

	return "download"
}

func hashTypeFromAlgo(algo string) (types.HashType, bool) {
	switch algo {
	case "md5":
		return types.HashTypeMD5, true
	case "sha1":
		return types.HashTypeSHA1, true
	case "sha256":
		return types.HashTypeSHA256, true
	case "sha512":
		return types.HashTypeSHA512, true
	default:
		return "", false
	}
}

func verifyDownloadHash(spec string, content []byte, overrides map[types.HashType]string) bool {
	parts := strings.SplitN(spec, ":", hashSpecPartCount)
	if len(parts) != hashSpecPartCount {
		return false
	}

	algo := strings.ToLower(strings.TrimSpace(parts[0]))
	expected := strings.ToLower(strings.TrimSpace(parts[1]))

	hashType, ok := hashTypeFromAlgo(algo)
	if !ok {
		return false
	}

	if override, hasOverride := overrides[hashType]; hasOverride && override != "" {
		return override == expected
	}

	hasher, valid := newHasherForType(hashType)
	if !valid {
		return false
	}

	_, _ = hasher.Write(content)
	actual := hex.EncodeToString(hasher.Sum(nil))

	return actual == expected
}
