package clientfake

import (
	"bytes"
	"context"
	"crypto/md5"  //nolint:gosec // Freebox hash API supports MD5 digests.
	"crypto/sha1" //nolint:gosec // Freebox hash API supports SHA-1 digests.
	"crypto/sha256"
	"crypto/sha512"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"iter"
	"maps"
	"mime"
	"net/http"
	goPath "path"
	"sort"
	"strings"

	"github.com/nikolalohinski/free-go/client"
	"github.com/nikolalohinski/free-go/types"
)

const (
	fsTaskCompletePercent   = 100
	firstCopySuffixIndex    = 2
	destinationConflictCode = "destination_conflict"
)

type fsEntry struct {
	isDir       bool
	content     []byte
	contentType string
	modTime     uint64
	hidden      bool
	hashes      map[types.HashType]string
	generation  uint64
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

// hasDotBaseSegment reports whether rawPath's final non-slash segment is "."
// or "..", which refer to the current or parent directory rather than a real
// child entry. Dotfiles such as ".thumbs", ".hidden", "..foo", and "a..b"
// return false.
func hasDotBaseSegment(rawPath string) bool {
	trimmed := strings.TrimRight(strings.TrimSpace(rawPath), "/")
	if trimmed == "" {
		return false
	}

	base := trimmed
	if idx := strings.LastIndex(trimmed, "/"); idx >= 0 {
		base = trimmed[idx+1:]
	}

	return base == "." || base == ".."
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

func (f *Fake) hasFileAncestorLocked(key string) bool {
	parentKey, _ := splitFSKey(key)
	if parentKey == "" {
		return false
	}

	parts := strings.Split(parentKey, "/")
	curr := ""

	for _, part := range parts {
		if curr == "" {
			curr = part
		} else {
			curr += "/" + part
		}

		if existing, ok := f.fsEntries[curr]; ok && !existing.isDir {
			return true
		}
	}

	return false
}

func (f *Fake) ensureParentDirsAtLocked(key string, modTime uint64) error {
	if _, ok := f.fsEntries[""]; !ok {
		f.fsEntries[""] = &fsEntry{
			isDir:      true,
			modTime:    modTime,
			generation: f.nextGenLocked(),
		}
	}

	parentKey, _ := splitFSKey(key)
	if parentKey == "" {
		return nil
	}

	if f.hasFileAncestorLocked(key) {
		return fmt.Errorf("parent path of %q is not a directory", key)
	}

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
				isDir:      true,
				modTime:    modTime,
				generation: f.nextGenLocked(),
			}
		}
	}

	return nil
}

func (f *Fake) writeFileAtLocked(
	key string,
	content []byte,
	contentType string,
	modTime uint64,
	allowReplaceDir bool,
) error {
	if key == "" {
		return errors.New(`cannot write regular file at root path "/"`)
	}

	if err := f.ensureParentDirsAtLocked(key, modTime); err != nil {
		return err
	}

	if existing, exists := f.fsEntries[key]; exists && existing.isDir {
		if !allowReplaceDir {
			return fmt.Errorf("destination %q is a directory", key)
		}

		f.removePathLocked(key)
	}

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
		modTime:     modTime,
		generation:  f.nextGenLocked(),
	}

	return nil
}

func (f *Fake) removePathLocked(key string) {
	if key != "" {
		delete(f.fsEntries, key)
	}

	delete(f.virtualDisks, key)

	prefix := key + "/"

	for existingKey := range f.fsEntries {
		if existingKey == "" {
			continue
		}

		if key == "" || strings.HasPrefix(existingKey, prefix) {
			delete(f.fsEntries, existingKey)
			delete(f.virtualDisks, existingKey)
		}
	}

	for existingKey := range f.virtualDisks {
		if key == "" || strings.HasPrefix(existingKey, prefix) {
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

func (f *Fake) cloneFSEntryLocked(entry *fsEntry) *fsEntry {
	copied := &fsEntry{
		isDir:       entry.isDir,
		contentType: entry.contentType,
		modTime:     entry.modTime,
		hidden:      entry.hidden,
		generation:  f.nextGenLocked(),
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

// GetFile returns a reader over a copy of the file bytes at path. Mirroring
// client/filesystem.go, a missing path or directory returns an HTTP-status
// error rather than client.ErrPathNotFound.
func (f *Fake) GetFile(ctx context.Context, rawPath string) (types.File, error) {
	if err := f.checkError(ctx, "GetFile"); err != nil {
		return types.File{}, err
	}

	f.mu.RLock()
	defer f.mu.RUnlock()

	key := normalizeFSKey(rawPath)
	entry, ok := f.fsEntries[key]

	if !ok {
		return types.File{}, fmt.Errorf(
			"failed with status '%d': server returned %q",
			http.StatusNotFound,
			"path not found",
		)
	}

	if entry.isDir {
		return types.File{}, fmt.Errorf(
			"failed with status '%d': server returned %q",
			http.StatusBadRequest,
			"path is a directory",
		)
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
		// Mirror client/filesystem.go: the Freebox v16.1 fs/ls endpoint returns
		// "." and ".." as ordinary entries, which ListFiles never yields, while
		// dotfiles such as ".thumbs", ".hidden", "..foo", and "a..b" remain.
		if childName == "." || childName == ".." {
			continue
		}

		childReqPath := goPath.Join(cleanDir, childName)
		files = append(files, buildFileInfoForRequest(childReqPath, f.fsEntries[childKey]))
	}

	return files, nil
}

// ListFiles iterates over sorted FileInfo entries for the direct children of
// dirPath, excluding dirPath itself and never yielding "." or ".." entries
// (dotfiles such as ".thumbs", ".hidden", "..foo", and "a..b" remain listed,
// mirroring client/filesystem.go). The snapshot is taken under a read lock
// that is released before yielding so callers may safely invoke other Fake
// methods during iteration. A canceled context (checked before the error hook,
// after the hook, after snapshotting even for empty directories, and before
// each yielded entry), error hook, or missing/non-dir path yields a single
// error with a zero FileInfo and ends the iteration.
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

		if err := ctx.Err(); err != nil {
			yield(types.FileInfo{}, fmt.Errorf("stopped listing the files at %q: %w", dirPath, err))

			return
		}

		files, err := f.snapshotDirChildren(dirPath)

		if ctxErr := ctx.Err(); ctxErr != nil {
			yield(types.FileInfo{}, fmt.Errorf("stopped listing the files at %q: %w", dirPath, ctxErr))

			return
		}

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
// client.ErrDestinationConflict if the target path already exists or if any
// ancestor is a regular file, or client.ErrPathNotFound if a non-root parent
// does not exist.
//
// Note: whether a real Freebox rejects regular-file destination ancestors
// synchronously vs asynchronously is unverified against a real device; the fake
// mirrors client/filesystem.go's destination_conflict mapping synchronously.
func (f *Fake) CreateDirectory(ctx context.Context, parent, name string) (string, error) {
	if err := f.checkError(ctx, "CreateDirectory"); err != nil {
		return "", err
	}

	modTime := f.nowUnixUint64()

	f.mu.Lock()
	defer f.mu.Unlock()

	if err := f.validateDirParentLocked(normalizeFSKey(parent)); err != nil {
		return "", err
	}

	if hasDotBaseSegment(name) {
		return "", client.ErrDestinationConflict
	}

	targetKey := joinFSKey(parent, name)
	targetParentKey, _ := splitFSKey(targetKey)

	if err := f.validateDirParentLocked(targetParentKey); err != nil {
		return "", err
	}

	if _, exists := f.fsEntries[targetKey]; exists {
		return "", client.ErrDestinationConflict
	}

	f.fsEntries[targetKey] = &fsEntry{
		isDir:      true,
		modTime:    modTime,
		generation: f.nextGenLocked(),
	}

	return goPath.Join(parent, name), nil
}

func (f *Fake) validateDirParentLocked(parentKey string) error {
	if f.hasFileAncestorLocked(parentKey) {
		return client.ErrDestinationConflict
	}

	parentEntry, exists := f.fsEntries[parentKey]
	if !exists {
		return client.ErrPathNotFound
	}

	if !parentEntry.isDir {
		return client.ErrDestinationConflict
	}

	return nil
}

// RemoveFiles removes all specified files and directory subtrees (clearing all
// descendants of "/" while preserving the constant root directory) and records
// a completed FileSystemTask.
func (f *Fake) RemoveFiles(ctx context.Context, paths []string) (types.FileSystemTask, error) {
	if err := f.checkError(ctx, "RemoveFiles"); err != nil {
		return types.FileSystemTask{}, err
	}

	now := f.nowUnix()

	f.mu.Lock()
	defer f.mu.Unlock()

	task := f.newFSTaskAtLocked(paths, "", now)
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
// applying mode on conflicts and recording a FileSystemTask. Mirroring
// client/filesystem.go, destination conflicts (existing destination with empty
// mode, or a regular-file destination ancestor) return
// client.ErrDestinationConflict synchronously without mutating sources.
// Unrecognized modes are rejected with a wrapped *client.APIError.
//
// Note: sync-vs-async rejection for regular-file destination ancestors is
// unverified against a real Freebox device.
func (f *Fake) MoveFiles(
	ctx context.Context,
	sources []string,
	destination string,
	mode types.FileMoveMode,
) (types.FileSystemTask, error) {
	if err := f.checkError(ctx, "MoveFiles"); err != nil {
		return types.FileSystemTask{}, err
	}

	return f.transferFiles(sources, destination, string(mode), true)
}

// CopyFiles copies files or directory subtrees from sources to destination,
// applying mode on conflicts and recording a FileSystemTask. Mirroring
// client/filesystem.go (which does not map destination_conflict on fs/cp/ to
// client.ErrDestinationConflict), destination conflicts (existing destination
// with empty mode, or a regular-file destination ancestor) return a wrapped
// *client.APIError with Code "destination_conflict" synchronously without
// mutating sources. Unrecognized modes are rejected with a wrapped
// *client.APIError.
//
// Note: sync-vs-async rejection for regular-file destination ancestors is
// unverified against a real Freebox device.
func (f *Fake) CopyFiles(
	ctx context.Context,
	sources []string,
	destination string,
	mode types.FileCopyMode,
) (types.FileSystemTask, error) {
	if err := f.checkError(ctx, "CopyFiles"); err != nil {
		return types.FileSystemTask{}, err
	}

	return f.transferFiles(sources, destination, string(mode), false)
}

func (f *Fake) newFSTaskAtLocked(sources []string, destination string, now int64) types.FileSystemTask {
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

func isValidTransferMode(mode string) bool {
	switch mode {
	case "",
		string(types.FileCopyModeOverwrite),
		string(types.FileCopyModeSkip),
		string(types.FileCopyModeBoth),
		string(types.FileCopyModeRecent):
		return true
	default:
		return false
	}
}

func transferConflictError(move bool, message string) error {
	if move {
		return client.ErrDestinationConflict
	}

	return fmt.Errorf("failed to POST to fs/cp/ endpoint: %w", &client.APIError{
		Code:    destinationConflictCode,
		Message: message,
	})
}

func invalidTransferModeError(move bool, mode string) error {
	endpoint := "fs/cp/"
	if move {
		endpoint = "fs/mv/"
	}

	return fmt.Errorf("failed to POST to %s endpoint: %w", endpoint, &client.APIError{
		Code:    "invalid_arg",
		Message: fmt.Sprintf("unsupported transfer mode %q", mode),
	})
}

type plannedTransfer struct {
	srcKey    string
	dstKey    string
	skip      bool
	overwrite bool
}

func isPathOverlappingAny(pathKey string, targets []string) bool {
	for _, target := range targets {
		if pathKey == target ||
			strings.HasPrefix(pathKey, target+"/") ||
			strings.HasPrefix(target, pathKey+"/") {
			return true
		}
	}

	return false
}

// executeTransferStepLocked resolves each source against the live staged tree
// while consulting initialEntries (the immutable pre-transfer snapshot) so a
// parent-first move of a same-basename parent/child pair still detects the
// destination collision instead of masking it as FileTaskErrorFileNotFound.
//
// Note: exact Freebox firmware responses for overlapping multi-source requests
// are unverified against a real device; client/filesystem.go maps
// destination_conflict on fs/mv/ and returns fs/cp/ errors wrapped.
func (f *Fake) executeTransferStepLocked(
	src, rawDstKey, mode string,
	multiSource, move bool,
	modTime uint64,
	initialEntries map[string]*fsEntry,
	writtenDestinations *[]string,
	task *types.FileSystemTask,
) error {
	srcKey := normalizeFSKey(src)
	if isPathOverlappingAny(srcKey, *writtenDestinations) {
		task.Error = types.FileTaskErrorCopyIntoItself

		return nil
	}

	srcEntry, existsNow, ok := lookupTransferSource(f.fsEntries, initialEntries, srcKey)
	if !ok {
		task.Error = types.FileTaskErrorFileNotFound

		return nil
	}

	dstKey := f.resolveTransferDestLocked(srcKey, srcEntry, rawDstKey, multiSource)
	if !validateTransferPaths(srcKey, dstKey, task) {
		return nil
	}

	step, err := f.planTransferStepLocked(srcKey, srcEntry, dstKey, mode, move, *writtenDestinations)
	if err != nil {
		return err
	}

	if !existsNow {
		task.Error = types.FileTaskErrorFileNotFound

		return nil
	}

	if step.skip {
		return nil
	}

	f.applyTransferStepLocked(step, move, modTime, writtenDestinations)

	return nil
}

func lookupTransferSource(
	liveEntries, initialEntries map[string]*fsEntry,
	srcKey string,
) (entry *fsEntry, existsNow, ok bool) {
	if live, exists := liveEntries[srcKey]; exists {
		return live, true, true
	}

	if initial, existed := initialEntries[srcKey]; existed {
		return initial, false, true
	}

	return nil, false, false
}

func validateTransferPaths(srcKey, dstKey string, task *types.FileSystemTask) bool {
	if srcKey == dstKey {
		task.Error = types.FileTaskErrorSameFile

		return false
	}

	if isNestedTransfer(srcKey, dstKey) {
		task.Error = types.FileTaskErrorCopyIntoItself

		return false
	}

	return true
}

func (f *Fake) planTransferStepLocked(
	srcKey string,
	srcEntry *fsEntry,
	dstKey, mode string,
	move bool,
	writtenDestinations []string,
) (plannedTransfer, error) {
	if f.hasFileAncestorLocked(dstKey) {
		return plannedTransfer{}, transferConflictError(move, "destination ancestor is not a directory")
	}

	step, err := f.planConflictLocked(srcKey, srcEntry, dstKey, mode, move)
	if err != nil {
		return plannedTransfer{}, err
	}

	if !step.skip && isPathOverlappingAny(step.dstKey, writtenDestinations) {
		return plannedTransfer{}, transferConflictError(
			move,
			"destination collides with another transfer in the same request",
		)
	}

	return step, nil
}

func (f *Fake) applyTransferStepLocked(
	step plannedTransfer,
	move bool,
	modTime uint64,
	writtenDestinations *[]string,
) {
	if step.overwrite {
		f.removePathLocked(step.dstKey)
	}

	_ = f.ensureParentDirsAtLocked(step.dstKey, modTime)
	f.copySubtreeLocked(step.srcKey, step.dstKey)
	*writtenDestinations = append(*writtenDestinations, step.dstKey)

	if move {
		f.removePathLocked(step.srcKey)
	}
}

func (f *Fake) planConflictLocked(
	srcKey string,
	srcEntry *fsEntry,
	dstKey, mode string,
	move bool,
) (plannedTransfer, error) {
	existing, exists := f.fsEntries[dstKey]
	if !exists {
		return plannedTransfer{srcKey: srcKey, dstKey: dstKey}, nil
	}

	switch mode {
	case string(types.FileCopyModeSkip):
		return plannedTransfer{srcKey: srcKey, dstKey: dstKey, skip: true}, nil
	case string(types.FileCopyModeRecent):
		if srcEntry.modTime <= existing.modTime {
			return plannedTransfer{srcKey: srcKey, dstKey: dstKey, skip: true}, nil
		}

		return plannedTransfer{srcKey: srcKey, dstKey: dstKey, overwrite: true}, nil
	case string(types.FileCopyModeBoth):
		return plannedTransfer{srcKey: srcKey, dstKey: f.nextUniqueKeyLocked(dstKey)}, nil
	case string(types.FileCopyModeOverwrite):
		return plannedTransfer{srcKey: srcKey, dstKey: dstKey, overwrite: true}, nil
	default:
		return plannedTransfer{}, transferConflictError(move, "file or folder already exists")
	}
}

func (f *Fake) transferFiles(
	sources []string,
	destination, mode string,
	move bool,
) (types.FileSystemTask, error) {
	if !isValidTransferMode(mode) {
		return types.FileSystemTask{}, invalidTransferModeError(move, mode)
	}

	nowTime := f.now()
	nowUnix := nowTime.Unix()
	modTime := unixUint64(nowTime)

	f.mu.Lock()
	defer f.mu.Unlock()

	rawDstKey := normalizeFSKey(destination)
	initialEntries, restore := f.snapshotFSStateLocked()

	multiSource := len(sources) > 1
	writtenDestinations := make([]string, 0, len(sources))

	var taskDraft types.FileSystemTask
	taskDraft.Error = types.FileTaskErrorNone

	for _, src := range sources {
		syncErr := f.executeTransferStepLocked(
			src, rawDstKey, mode, multiSource, move, modTime, initialEntries, &writtenDestinations, &taskDraft,
		)
		if syncErr != nil {
			restore()

			return types.FileSystemTask{}, syncErr
		}

		if taskDraft.Error != types.FileTaskErrorNone {
			restore()

			task := f.newTransferTaskLocked(sources, destination, nowUnix, move)
			task.Error = taskDraft.Error

			return f.failFSTaskLocked(task), nil
		}
	}

	task := f.newTransferTaskLocked(sources, destination, nowUnix, move)
	task.NumberFilesDone = int64(len(sources))
	f.fsTasks[task.ID] = task

	return cloneFSTask(task), nil
}

func (f *Fake) snapshotFSStateLocked() (map[string]*fsEntry, func()) {
	savedEntries := maps.Clone(f.fsEntries)
	savedDisks := maps.Clone(f.virtualDisks)
	savedGen := f.nextFSGen

	return savedEntries, func() {
		f.fsEntries = savedEntries
		f.virtualDisks = savedDisks
		f.nextFSGen = savedGen
	}
}

func (f *Fake) newTransferTaskLocked(
	sources []string,
	destination string,
	nowUnix int64,
	move bool,
) types.FileSystemTask {
	task := f.newFSTaskAtLocked(sources, destination, nowUnix)
	task.Type = types.FileTaskTypeCopy

	if move {
		task.Type = types.FileTaskTypeMove
	}

	task.NumberFiles = int64(len(sources))

	return task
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

func (f *Fake) copySubtreeLocked(srcKey, dstKey string) {
	srcEntry := f.fsEntries[srcKey]
	f.fsEntries[dstKey] = f.cloneFSEntryLocked(srcEntry)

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
		f.fsEntries[newKey] = f.cloneFSEntryLocked(f.fsEntries[childKey])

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

	now := f.nowUnix()

	f.mu.Lock()
	defer f.mu.Unlock()

	task := f.newFSTaskAtLocked([]string{string(payload.Path)}, "", now)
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
//
// In client/filesystem.go (ExtractFile), the real client does not map any
// sentinel errors on fs/extract/ and returns the created FileSystemTask (with
// task-level error codes on failure). Extracting an extensionless archive onto
// its own source path fails the task with FileTaskErrorSameFile without
// overwriting or deleting the source. Note: sync-vs-async rejection for
// regular-file destination ancestors is unverified against a real device.
func (f *Fake) ExtractFile(ctx context.Context, payload types.ExtractFilePayload) (types.FileSystemTask, error) {
	if err := f.checkError(ctx, "ExtractFile"); err != nil {
		return types.FileSystemTask{}, err
	}

	nowTime := f.now()
	nowUnix := nowTime.Unix()
	modTime := unixUint64(nowTime)

	f.mu.Lock()
	defer f.mu.Unlock()

	task := f.newFSTaskAtLocked([]string{string(payload.Src)}, string(payload.Dst), nowUnix)
	task.Type = types.FileTaskTypeExtract

	srcKey := normalizeFSKey(string(payload.Src))
	srcEntry, ok := f.fsEntries[srcKey]

	if !ok || srcEntry.isDir {
		task.Error = types.FileTaskErrorFileNotFound

		return f.failFSTaskLocked(task), nil
	}

	dstDirKey := normalizeFSKey(string(payload.Dst))
	if !f.canPrepareExtractDestLocked(dstDirKey) {
		task.Error = types.FileTaskErrorDestIsNotDir

		return f.failFSTaskLocked(task), nil
	}

	outName := extractedFileName(srcKey)
	outKey := joinFSKey(dstDirKey, outName)

	if !f.validateExtractTargetLocked(srcKey, outKey, payload.Overwrite, &task) {
		return f.failFSTaskLocked(task), nil
	}

	f.prepareExtractDestLocked(dstDirKey, modTime)

	if err := f.writeFileAtLocked(outKey, srcEntry.content, detectContentType(outName), modTime, false); err != nil {
		task.Error = types.FileTaskErrorDestIsNotDir

		return f.failFSTaskLocked(task), nil
	}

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

func (f *Fake) validateExtractTargetLocked(
	srcKey, outKey string,
	overwrite bool,
	task *types.FileSystemTask,
) bool {
	if outKey == srcKey {
		task.Error = types.FileTaskErrorSameFile

		return false
	}

	existing, exists := f.fsEntries[outKey]
	if !exists {
		return true
	}

	if existing.isDir {
		task.Error = types.FileTaskErrorOverwriteFailed

		return false
	}

	if !overwrite {
		task.Error = types.FileTaskErrorFileExists

		return false
	}

	return true
}

func (f *Fake) canPrepareExtractDestLocked(dstDirKey string) bool {
	if dstDirKey == "" {
		return true
	}

	if existing, exists := f.fsEntries[dstDirKey]; exists && !existing.isDir {
		return false
	}

	return !f.hasFileAncestorLocked(dstDirKey)
}

func (f *Fake) prepareExtractDestLocked(dstDirKey string, modTime uint64) {
	if dstDirKey == "" {
		return
	}

	_ = f.ensureParentDirsAtLocked(dstDirKey, modTime)

	if _, exists := f.fsEntries[dstDirKey]; !exists {
		f.fsEntries[dstDirKey] = &fsEntry{
			isDir:      true,
			modTime:    modTime,
			generation: f.nextGenLocked(),
		}
	}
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
// result, or returns client.ErrTaskNotFound if it does not exist.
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
