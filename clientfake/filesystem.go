package clientfake

import (
	"bytes"
	"context"
	"crypto/md5"  //nolint:gosec // Freebox hash API supports MD5 digests.
	"crypto/sha1" //nolint:gosec // Freebox hash API supports SHA-1 digests.
	"crypto/sha256"
	"crypto/sha512"
	"encoding/hex"
	"fmt"
	"hash"
	"iter"
	"mime"
	goPath "path"
	"sort"
	"strings"

	"github.com/nikolalohinski/free-go/client"
	"github.com/nikolalohinski/free-go/types"
)

const (
	fsTaskCompletePercent = 100
	firstCopySuffixIndex  = 2
)

type fsEntry struct {
	isDir       bool
	content     []byte
	contentType string
	modTime     uint64
	hidden      bool
	hashes      map[types.HashType]string
}

// normalizeFSKey converts any Freebox path (with or without leading/trailing
// slash) into a canonical lookup key without a leading slash. Root "/" maps to
// "".
func normalizeFSKey(rawPath string) string {
	cleaned := goPath.Clean("/" + strings.TrimSpace(rawPath))

	return strings.TrimPrefix(cleaned, "/")
}

func joinFSKey(parent, name string) string {
	parentKey := normalizeFSKey(parent)
	trimmedName := strings.Trim(name, "/")

	if parentKey == "" {
		return normalizeFSKey(trimmedName)
	}

	if trimmedName == "" {
		return parentKey
	}

	return normalizeFSKey(parentKey + "/" + trimmedName)
}

func splitFSKey(key string) (parentKey, name string) {
	if key == "" {
		return "", ""
	}

	idx := strings.LastIndex(key, "/")
	if idx < 0 {
		return "", key
	}

	return key[:idx], key[idx+1:]
}

func buildFileInfoForRequest(reqPath string, entry *fsEntry) types.FileInfo {
	clean := goPath.Clean(reqPath)
	parent := goPath.Dir(clean)
	name := goPath.Base(clean)

	switch {
	case clean == "/":
		parent = "/"
		name = ""
	case parent == ".":
		parent = ""
	}

	info := types.FileInfo{
		Parent:       types.Base64Path(parent),
		Modification: entry.modTime,
		Hidden:       entry.hidden || strings.HasPrefix(name, "."),
		Name:         name,
		Path:         types.Base64Path(clean),
	}

	if entry.isDir {
		info.Type = types.FileTypeDirectory
		info.MimeType = "inode/directory"
	} else {
		info.Type = types.FileTypeFile
		info.SizeBytes = uint64(len(entry.content))
		info.MimeType = entry.contentType

		if info.MimeType == "" {
			info.MimeType = detectContentType(name)
		}
	}

	return info
}

func detectContentType(name string) string {
	if ext := goPath.Ext(name); ext != "" {
		if detected := mime.TypeByExtension(ext); detected != "" {
			return detected
		}
	}

	return "application/octet-stream"
}

func (f *Fake) ensureParentDirsLocked(key string) {
	parentKey, _ := splitFSKey(key)
	if parentKey == "" {
		return
	}

	now := f.nowUnixUint64()
	parts := strings.Split(parentKey, "/")
	curr := ""

	for _, part := range parts {
		if curr == "" {
			curr = part
		} else {
			curr += "/" + part
		}

		if _, ok := f.fsEntries[curr]; !ok {
			f.fsEntries[curr] = &fsEntry{
				isDir:   true,
				modTime: now,
			}
		}
	}
}

func (f *Fake) writeFileLocked(key string, content []byte, contentType string) {
	f.ensureParentDirsLocked(key)

	buf := make([]byte, len(content))
	copy(buf, content)

	if contentType == "" {
		_, name := splitFSKey(key)
		contentType = detectContentType(name)
	}

	delete(f.virtualDisks, key)
	f.fsEntries[key] = &fsEntry{
		isDir:       false,
		content:     buf,
		contentType: contentType,
		modTime:     f.nowUnixUint64(),
	}
}

func (f *Fake) removePathLocked(key string) {
	delete(f.fsEntries, key)
	delete(f.virtualDisks, key)

	prefix := key + "/"
	for existingKey := range f.fsEntries {
		if strings.HasPrefix(existingKey, prefix) {
			delete(f.fsEntries, existingKey)
			delete(f.virtualDisks, existingKey)
		}
	}
}

func (f *Fake) nextUniqueKeyLocked(dstKey string) string {
	ext := goPath.Ext(dstKey)
	base := strings.TrimSuffix(dstKey, ext)

	candidate := base + "_copy" + ext
	if _, exists := f.fsEntries[candidate]; !exists {
		return candidate
	}

	for idx := firstCopySuffixIndex; ; idx++ {
		candidate = fmt.Sprintf("%s_copy_%d%s", base, idx, ext)
		if _, exists := f.fsEntries[candidate]; !exists {
			return candidate
		}
	}
}

func cloneFSTask(task types.FileSystemTask) types.FileSystemTask {
	out := task
	if task.Sources != nil {
		out.Sources = make([]string, len(task.Sources))
		copy(out.Sources, task.Sources)
	}

	return out
}

func cloneFSEntry(entry *fsEntry) *fsEntry {
	copied := &fsEntry{
		isDir:       entry.isDir,
		contentType: entry.contentType,
		modTime:     entry.modTime,
		hidden:      entry.hidden,
	}
	if entry.content != nil {
		copied.content = make([]byte, len(entry.content))
		copy(copied.content, entry.content)
	}

	if entry.hashes != nil {
		copied.hashes = cloneHashes(entry.hashes)
	}

	return copied
}

// GetFileInfo returns metadata for the file or directory at path, or
// client.ErrPathNotFound if it does not exist.
func (f *Fake) GetFileInfo(ctx context.Context, rawPath string) (types.FileInfo, error) {
	if err := f.checkError(ctx, "GetFileInfo"); err != nil {
		return types.FileInfo{}, err
	}

	f.mu.RLock()
	defer f.mu.RUnlock()

	key := normalizeFSKey(rawPath)
	entry, ok := f.fsEntries[key]

	if !ok {
		return types.FileInfo{}, client.ErrPathNotFound
	}

	return buildFileInfoForRequest(rawPath, entry), nil
}

// GetFile returns a reader over a copy of the file bytes at path, or
// client.ErrPathNotFound if it does not exist or is a directory.
func (f *Fake) GetFile(ctx context.Context, rawPath string) (types.File, error) {
	if err := f.checkError(ctx, "GetFile"); err != nil {
		return types.File{}, err
	}

	f.mu.RLock()
	defer f.mu.RUnlock()

	key := normalizeFSKey(rawPath)
	entry, ok := f.fsEntries[key]

	if !ok || entry.isDir {
		return types.File{}, client.ErrPathNotFound
	}

	buf := make([]byte, len(entry.content))
	copy(buf, entry.content)

	_, name := splitFSKey(key)
	contentType := entry.contentType

	if contentType == "" {
		contentType = detectContentType(name)
	}

	return types.File{
		ContentType: contentType,
		FileName:    name,
		Content:     bytes.NewReader(buf),
	}, nil
}

func (f *Fake) snapshotDirChildren(dirPath string) ([]types.FileInfo, error) {
	f.mu.RLock()
	defer f.mu.RUnlock()

	dirKey := normalizeFSKey(dirPath)
	entry, ok := f.fsEntries[dirKey]

	if !ok || !entry.isDir {
		return nil, client.ErrPathNotFound
	}

	cleanDir := goPath.Clean(dirPath)

	var childKeys []string

	for existingKey := range f.fsEntries {
		if existingKey == "" || existingKey == dirKey {
			continue
		}

		parentKey, _ := splitFSKey(existingKey)
		if parentKey == dirKey {
			childKeys = append(childKeys, existingKey)
		}
	}

	sort.Strings(childKeys)

	files := make([]types.FileInfo, 0, len(childKeys))

	for _, childKey := range childKeys {
		_, childName := splitFSKey(childKey)
		childReqPath := goPath.Join(cleanDir, childName)
		files = append(files, buildFileInfoForRequest(childReqPath, f.fsEntries[childKey]))
	}

	return files, nil
}

// ListFiles iterates over sorted FileInfo entries for the direct children of
// dirPath, excluding dirPath itself. The snapshot is taken under a read lock
// that is released before yielding so callers may safely invoke other Fake
// methods during iteration. A canceled context, error hook, or missing/non-dir
// path yields a single error with a zero FileInfo and ends the iteration.
func (f *Fake) ListFiles(ctx context.Context, dirPath string) iter.Seq2[types.FileInfo, error] {
	return func(yield func(types.FileInfo, error) bool) {
		if err := ctx.Err(); err != nil {
			yield(types.FileInfo{}, fmt.Errorf("stopped listing the files at %q: %w", dirPath, err))

			return
		}

		if err := f.checkError(ctx, "ListFiles"); err != nil {
			yield(types.FileInfo{}, err)

			return
		}

		files, err := f.snapshotDirChildren(dirPath)
		if err != nil {
			yield(types.FileInfo{}, err)

			return
		}

		for _, info := range files {
			if err := ctx.Err(); err != nil {
				yield(types.FileInfo{}, fmt.Errorf("stopped listing the files at %q: %w", dirPath, err))

				return
			}

			if !yield(info, nil) {
				return
			}
		}
	}
}

// CreateDirectory creates a directory named name under parent. Returns
// client.ErrDestinationConflict if the target path already exists, or
// client.ErrPathNotFound if a non-root parent does not exist or is not a
// directory.
func (f *Fake) CreateDirectory(ctx context.Context, parent, name string) (string, error) {
	if err := f.checkError(ctx, "CreateDirectory"); err != nil {
		return "", err
	}

	f.mu.Lock()
	defer f.mu.Unlock()

	parentKey := normalizeFSKey(parent)
	if parentKey != "" {
		parentEntry, ok := f.fsEntries[parentKey]
		if !ok || !parentEntry.isDir {
			return "", client.ErrPathNotFound
		}
	}

	targetKey := joinFSKey(parent, name)
	if _, exists := f.fsEntries[targetKey]; exists {
		return "", client.ErrDestinationConflict
	}

	f.fsEntries[targetKey] = &fsEntry{
		isDir:   true,
		modTime: f.nowUnixUint64(),
	}

	return goPath.Join(parent, name), nil
}

// RemoveFiles removes all specified files and directory subtrees and records a
// completed FileSystemTask.
func (f *Fake) RemoveFiles(ctx context.Context, paths []string) (types.FileSystemTask, error) {
	if err := f.checkError(ctx, "RemoveFiles"); err != nil {
		return types.FileSystemTask{}, err
	}

	f.mu.Lock()
	defer f.mu.Unlock()

	task := f.newFSTaskLocked(paths, "")
	task.Type = types.FileTaskTypeRemove
	task.NumberFiles = int64(len(paths))

	for _, rawPath := range paths {
		if _, ok := f.fsEntries[normalizeFSKey(rawPath)]; !ok {
			task.Error = types.FileTaskErrorFileNotFound

			return f.failFSTaskLocked(task), nil
		}
	}

	for _, rawPath := range paths {
		f.removePathLocked(normalizeFSKey(rawPath))

		task.NumberFilesDone++
	}

	f.fsTasks[task.ID] = task

	return cloneFSTask(task), nil
}

// MoveFiles moves files or directory subtrees from sources to destination,
// applying mode on conflicts and recording a FileSystemTask.
func (f *Fake) MoveFiles(
	ctx context.Context,
	sources []string,
	destination string,
	mode types.FileMoveMode,
) (types.FileSystemTask, error) {
	if err := f.checkError(ctx, "MoveFiles"); err != nil {
		return types.FileSystemTask{}, err
	}

	return f.transferFiles(sources, destination, string(mode), true), nil
}

// CopyFiles copies files or directory subtrees from sources to destination,
// applying mode on conflicts and recording a FileSystemTask.
func (f *Fake) CopyFiles(
	ctx context.Context,
	sources []string,
	destination string,
	mode types.FileCopyMode,
) (types.FileSystemTask, error) {
	if err := f.checkError(ctx, "CopyFiles"); err != nil {
		return types.FileSystemTask{}, err
	}

	return f.transferFiles(sources, destination, string(mode), false), nil
}

func (f *Fake) newFSTaskLocked(sources []string, destination string) types.FileSystemTask {
	now := f.nowUnix()
	f.nextFSTaskID++

	return types.FileSystemTask{
		ID:               f.nextFSTaskID,
		State:            types.FileTaskStateDone,
		Error:            types.FileTaskErrorNone,
		CreatedTimestamp: now,
		StartedTimestamp: now,
		DoneTimestamp:    now,
		ProgressPercent:  fsTaskCompletePercent,
		Sources:          append([]string(nil), sources...),
		Destination:      destination,
	}
}

func (f *Fake) failFSTaskLocked(task types.FileSystemTask) types.FileSystemTask {
	task.State = types.FileTaskStateFailed
	task.ProgressPercent = 0
	f.fsTasks[task.ID] = task

	return cloneFSTask(task)
}

func (f *Fake) transferFiles(sources []string, destination, mode string, move bool) types.FileSystemTask {
	f.mu.Lock()
	defer f.mu.Unlock()

	task := f.newFSTaskLocked(sources, destination)
	task.Type = types.FileTaskTypeCopy

	if move {
		task.Type = types.FileTaskTypeMove
	}

	task.NumberFiles = int64(len(sources))

	rawDstKey := normalizeFSKey(destination)

	for _, src := range sources {
		if !f.transferSingleLocked(&task, src, rawDstKey, mode, move, len(sources) > 1) {
			return f.failFSTaskLocked(task)
		}

		task.NumberFilesDone++
	}

	f.fsTasks[task.ID] = task

	return cloneFSTask(task)
}

func (f *Fake) transferSingleLocked(
	task *types.FileSystemTask,
	src, rawDstKey, mode string,
	move, multiSource bool,
) bool {
	srcKey := normalizeFSKey(src)
	srcEntry, ok := f.fsEntries[srcKey]

	if !ok {
		task.Error = types.FileTaskErrorFileNotFound

		return false
	}

	dstKey := f.resolveTransferDestLocked(srcKey, srcEntry, rawDstKey, multiSource)
	if srcKey == dstKey {
		task.Error = types.FileTaskErrorSameFile

		return false
	}

	if isNestedTransfer(srcKey, dstKey) {
		task.Error = types.FileTaskErrorCopyIntoItself

		return false
	}

	dstKey, skip := f.resolveTransferConflictLocked(srcEntry, dstKey, mode)
	if skip {
		return true
	}

	f.ensureParentDirsLocked(dstKey)
	f.copySubtreeLocked(srcKey, dstKey)

	if move {
		f.removePathLocked(srcKey)
	}

	return true
}

func (f *Fake) resolveTransferDestLocked(
	srcKey string,
	srcEntry *fsEntry,
	rawDstKey string,
	multiSource bool,
) string {
	if multiSource {
		_, base := splitFSKey(srcKey)

		return joinFSKey(rawDstKey, base)
	}

	if dstEntry, exists := f.fsEntries[rawDstKey]; exists && dstEntry.isDir && !srcEntry.isDir {
		_, base := splitFSKey(srcKey)

		return joinFSKey(rawDstKey, base)
	}

	return rawDstKey
}

func isNestedTransfer(srcKey, dstKey string) bool {
	return srcKey == "" || dstKey == "" ||
		strings.HasPrefix(dstKey, srcKey+"/") ||
		strings.HasPrefix(srcKey, dstKey+"/")
}

func (f *Fake) resolveTransferConflictLocked(
	srcEntry *fsEntry,
	dstKey, mode string,
) (resolvedKey string, skip bool) {
	existing, exists := f.fsEntries[dstKey]
	if !exists {
		return dstKey, false
	}

	switch mode {
	case string(types.FileCopyModeSkip):
		return dstKey, true
	case string(types.FileCopyModeRecent):
		if srcEntry.modTime <= existing.modTime {
			return dstKey, true
		}

		f.removePathLocked(dstKey)
	case string(types.FileCopyModeBoth):
		return f.nextUniqueKeyLocked(dstKey), false
	default:
		// Overwrite mode (or empty default).
		f.removePathLocked(dstKey)
	}

	return dstKey, false
}

func (f *Fake) copySubtreeLocked(srcKey, dstKey string) {
	srcEntry := f.fsEntries[srcKey]
	f.fsEntries[dstKey] = cloneFSEntry(srcEntry)

	if disk, ok := f.virtualDisks[srcKey]; ok {
		f.virtualDisks[dstKey] = disk
	}

	if !srcEntry.isDir {
		return
	}

	prefix := srcKey + "/"

	var childKeys []string

	for existingKey := range f.fsEntries {
		if strings.HasPrefix(existingKey, prefix) {
			childKeys = append(childKeys, existingKey)
		}
	}

	for _, childKey := range childKeys {
		rel := strings.TrimPrefix(childKey, prefix)
		newKey := dstKey + "/" + rel
		f.fsEntries[newKey] = cloneFSEntry(f.fsEntries[childKey])

		if disk, ok := f.virtualDisks[childKey]; ok {
			f.virtualDisks[newKey] = disk
		}
	}
}

func newHasherForType(hashType types.HashType) (hash.Hash, bool) {
	switch hashType {
	case types.HashTypeMD5:
		return md5.New(), true //nolint:gosec // Freebox hash API supports MD5 digests.
	case types.HashTypeSHA1:
		return sha1.New(), true //nolint:gosec // Freebox hash API supports SHA-1 digests.
	case types.HashTypeSHA256:
		return sha256.New(), true
	case types.HashTypeSHA512:
		return sha512.New(), true
	default:
		return nil, false
	}
}

// AddHashFileTask computes the requested cryptographic digest (md5, sha1,
// sha256, sha512) of the file in memory and records a FileSystemTask whose
// digest can be fetched via GetHashResult. Missing files or unknown hash types
// produce a failed task rather than an immediate transport error.
func (f *Fake) AddHashFileTask(ctx context.Context, payload types.HashPayload) (types.FileSystemTask, error) {
	if err := f.checkError(ctx, "AddHashFileTask"); err != nil {
		return types.FileSystemTask{}, err
	}

	f.mu.Lock()
	defer f.mu.Unlock()

	task := f.newFSTaskLocked([]string{string(payload.Path)}, "")
	task.Type = types.FileTaskTypeHash

	key := normalizeFSKey(string(payload.Path))
	entry, ok := f.fsEntries[key]

	if !ok || entry.isDir {
		task.Error = types.FileTaskErrorFileNotFound

		return f.failFSTaskLocked(task), nil
	}

	hasher, valid := newHasherForType(payload.HashType)
	if !valid {
		task.Error = types.FileTaskErrorUnknownHashType

		return f.failFSTaskLocked(task), nil
	}

	var digest string
	if override, hasOverride := entry.hashes[payload.HashType]; hasOverride && override != "" {
		digest = override
	} else {
		_, _ = hasher.Write(entry.content)
		digest = hex.EncodeToString(hasher.Sum(nil))
	}

	task.TotalBytes = int64(len(entry.content))
	task.TotalBytesDone = int64(len(entry.content))
	task.NumberFiles = 1
	task.NumberFilesDone = 1
	f.fsTasks[task.ID] = task
	f.hashResults[task.ID] = digest

	return cloneFSTask(task), nil
}

// GetHashResult returns the computed hex digest for a completed hash task, or
// client.ErrTaskNotFound if the task does not exist or has no hash result.
func (f *Fake) GetHashResult(ctx context.Context, identifier int64) (string, error) {
	if err := f.checkError(ctx, "GetHashResult"); err != nil {
		return "", err
	}

	f.mu.RLock()
	defer f.mu.RUnlock()

	digest, ok := f.hashResults[identifier]
	if !ok {
		return "", client.ErrTaskNotFound
	}

	return digest, nil
}

// ExtractFile extracts an archive file from payload.Src into payload.Dst and
// records a FileSystemTask.
func (f *Fake) ExtractFile(ctx context.Context, payload types.ExtractFilePayload) (types.FileSystemTask, error) {
	if err := f.checkError(ctx, "ExtractFile"); err != nil {
		return types.FileSystemTask{}, err
	}

	f.mu.Lock()
	defer f.mu.Unlock()

	task := f.newFSTaskLocked([]string{string(payload.Src)}, string(payload.Dst))
	task.Type = types.FileTaskTypeExtract

	srcKey := normalizeFSKey(string(payload.Src))
	srcEntry, ok := f.fsEntries[srcKey]

	if !ok || srcEntry.isDir {
		task.Error = types.FileTaskErrorFileNotFound

		return f.failFSTaskLocked(task), nil
	}

	dstDirKey := normalizeFSKey(string(payload.Dst))
	if !f.prepareExtractDestLocked(dstDirKey) {
		task.Error = types.FileTaskErrorDestIsNotDir

		return f.failFSTaskLocked(task), nil
	}

	outName := extractedFileName(srcKey)
	outKey := joinFSKey(dstDirKey, outName)

	if _, exists := f.fsEntries[outKey]; exists && !payload.Overwrite {
		task.Error = types.FileTaskErrorFileExists

		return f.failFSTaskLocked(task), nil
	}

	f.writeFileLocked(outKey, srcEntry.content, detectContentType(outName))

	if payload.DeleteArchive {
		f.removePathLocked(srcKey)
	}

	task.NumberFiles = 1
	task.NumberFilesDone = 1
	task.TotalBytes = int64(len(srcEntry.content))
	task.TotalBytesDone = int64(len(srcEntry.content))
	f.fsTasks[task.ID] = task

	return cloneFSTask(task), nil
}

func (f *Fake) prepareExtractDestLocked(dstDirKey string) bool {
	if dstDirKey == "" {
		return true
	}

	if existing, exists := f.fsEntries[dstDirKey]; exists && !existing.isDir {
		return false
	}

	f.ensureParentDirsLocked(dstDirKey)

	if _, exists := f.fsEntries[dstDirKey]; !exists {
		f.fsEntries[dstDirKey] = &fsEntry{
			isDir:   true,
			modTime: f.nowUnixUint64(),
		}
	}

	return true
}

func extractedFileName(srcKey string) string {
	_, base := splitFSKey(srcKey)
	ext := goPath.Ext(base)
	outName := strings.TrimSuffix(base, ext)

	if outName == "" {
		return base + ".extracted"
	}

	return outName
}

// ListFileSystemTasks returns all filesystem tasks sorted by ID.
func (f *Fake) ListFileSystemTasks(ctx context.Context) ([]types.FileSystemTask, error) {
	if err := f.checkError(ctx, "ListFileSystemTasks"); err != nil {
		return nil, err
	}

	f.mu.RLock()
	defer f.mu.RUnlock()

	ids := make([]int64, 0, len(f.fsTasks))
	for id := range f.fsTasks {
		ids = append(ids, id)
	}

	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })

	result := make([]types.FileSystemTask, 0, len(ids))
	for _, id := range ids {
		result = append(result, cloneFSTask(f.fsTasks[id]))
	}

	return result, nil
}

// GetFileSystemTask returns the filesystem task with the given ID, or
// client.ErrTaskNotFound if it does not exist.
func (f *Fake) GetFileSystemTask(ctx context.Context, identifier int64) (types.FileSystemTask, error) {
	if err := f.checkError(ctx, "GetFileSystemTask"); err != nil {
		return types.FileSystemTask{}, err
	}

	f.mu.RLock()
	defer f.mu.RUnlock()

	task, ok := f.fsTasks[identifier]
	if !ok {
		return types.FileSystemTask{}, client.ErrTaskNotFound
	}

	return cloneFSTask(task), nil
}

// UpdateFileSystemTask updates the state of a filesystem task, or returns
// client.ErrTaskNotFound if it does not exist.
func (f *Fake) UpdateFileSystemTask(
	ctx context.Context,
	identifier int64,
	payload types.FileSytemTaskUpdate,
) (types.FileSystemTask, error) {
	if err := f.checkError(ctx, "UpdateFileSystemTask"); err != nil {
		return types.FileSystemTask{}, err
	}

	f.mu.Lock()
	defer f.mu.Unlock()

	task, ok := f.fsTasks[identifier]
	if !ok {
		return types.FileSystemTask{}, client.ErrTaskNotFound
	}

	if payload.State != "" {
		task.State = payload.State
	}

	f.fsTasks[identifier] = task

	return cloneFSTask(task), nil
}

// DeleteFileSystemTask removes a filesystem task and any associated hash
// result, or returns client.ErrTaskNotFound if the task does not exist.
func (f *Fake) DeleteFileSystemTask(ctx context.Context, identifier int64) error {
	if err := f.checkError(ctx, "DeleteFileSystemTask"); err != nil {
		return err
	}

	f.mu.Lock()
	defer f.mu.Unlock()

	if _, ok := f.fsTasks[identifier]; !ok {
		return client.ErrTaskNotFound
	}

	delete(f.fsTasks, identifier)
	delete(f.hashResults, identifier)

	return nil
}
