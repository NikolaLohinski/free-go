package clientfake

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	goPath "path"
	"reflect"
	"sort"
	"strings"
	"time"
	"unsafe"

	"github.com/nikolalohinski/free-go/client"
	"github.com/nikolalohinski/free-go/types"
)

const (
	downloadCompleteBasisPoints = 10000
	hashSpecPartCount           = 2
)

type ownedFile struct {
	key        string
	generation uint64
}

type downloadEntry struct {
	task       types.DownloadTask
	ownedFiles []ownedFile
}

type visitKey struct {
	ptr      uintptr
	length   int
	capacity int
	typ      reflect.Type
}

func cloneReflectSlice(val reflect.Value, visiting map[visitKey]struct{}) (reflect.Value, error) {
	if val.IsNil() {
		return reflect.Zero(val.Type()), nil
	}

	if val.Len() > 0 {
		key := visitKey{
			ptr:      val.Pointer(),
			length:   val.Len(),
			capacity: val.Cap(),
			typ:      val.Type(),
		}
		if _, seen := visiting[key]; seen {
			return reflect.Value{}, fmt.Errorf("cyclic slice value of type %q", val.Type().String())
		}

		visiting[key] = struct{}{}
		defer delete(visiting, key)
	}

	out := reflect.MakeSlice(val.Type(), val.Len(), val.Len())

	for idx := range val.Len() {
		clonedElem, err := cloneReflectValue(val.Index(idx), visiting)
		if err != nil {
			return reflect.Value{}, err
		}

		out.Index(idx).Set(clonedElem)
	}

	return out, nil
}

func cloneReflectMap(val reflect.Value, visiting map[visitKey]struct{}) (reflect.Value, error) {
	if val.IsNil() {
		return reflect.Zero(val.Type()), nil
	}

	key := visitKey{ptr: val.Pointer(), typ: val.Type()}
	if _, seen := visiting[key]; seen {
		return reflect.Value{}, fmt.Errorf("cyclic map value of type %q", val.Type().String())
	}

	visiting[key] = struct{}{}
	defer delete(visiting, key)

	out := reflect.MakeMapWithSize(val.Type(), val.Len())

	iter := val.MapRange()
	for iter.Next() {
		clonedKey, err := cloneReflectValue(iter.Key(), visiting)
		if err != nil {
			return reflect.Value{}, err
		}

		clonedVal, err := cloneReflectValue(iter.Value(), visiting)
		if err != nil {
			return reflect.Value{}, err
		}

		out.SetMapIndex(clonedKey, clonedVal)
	}

	return out, nil
}

func cloneStructFields(dst reflect.Value, visiting map[visitKey]struct{}) error {
	for idx := range dst.NumField() {
		dstField := dst.Field(idx)

		// dst was freshly allocated via reflect.New, so every field (including
		// unexported fields and unexported embedded pointers) is addressable.
		rwField := reflect.NewAt(dstField.Type(), unsafe.Pointer(dstField.UnsafeAddr())).Elem()

		clonedField, err := cloneReflectValue(rwField, visiting)
		if err != nil {
			return err
		}

		rwField.Set(clonedField)
	}

	return nil
}

func cloneReflectStruct(val reflect.Value, visiting map[visitKey]struct{}) (reflect.Value, error) {
	dst := reflect.New(val.Type()).Elem()
	dst.Set(val)

	if err := cloneStructFields(dst, visiting); err != nil {
		return reflect.Value{}, err
	}

	return dst, nil
}

func cloneReflectArray(val reflect.Value, visiting map[visitKey]struct{}) (reflect.Value, error) {
	out := reflect.New(val.Type()).Elem()

	for idx := range val.Len() {
		clonedElem, err := cloneReflectValue(val.Index(idx), visiting)
		if err != nil {
			return reflect.Value{}, err
		}

		out.Index(idx).Set(clonedElem)
	}

	return out, nil
}

func cloneReflectPointer(val reflect.Value, visiting map[visitKey]struct{}) (reflect.Value, error) {
	if val.IsNil() {
		return reflect.Zero(val.Type()), nil
	}

	key := visitKey{ptr: val.Pointer(), typ: val.Type()}
	if _, seen := visiting[key]; seen {
		return reflect.Value{}, fmt.Errorf("cyclic pointer value of type %q", val.Type().String())
	}

	visiting[key] = struct{}{}
	defer delete(visiting, key)

	clonedElem, err := cloneReflectValue(val.Elem(), visiting)
	if err != nil {
		return reflect.Value{}, err
	}

	out := reflect.New(val.Type().Elem())
	out.Elem().Set(clonedElem)

	return out.Convert(val.Type()), nil
}

func cloneReflectInterface(val reflect.Value, visiting map[visitKey]struct{}) (reflect.Value, error) {
	if val.IsNil() {
		return reflect.Zero(val.Type()), nil
	}

	return cloneReflectValue(val.Elem(), visiting)
}

func cloneReflectValue(val reflect.Value, visiting map[visitKey]struct{}) (reflect.Value, error) {
	if !val.IsValid() {
		return val, nil
	}

	//nolint:exhaustive // Only composite kinds can hold mutable references.
	switch val.Kind() {
	case reflect.Slice:
		return cloneReflectSlice(val, visiting)
	case reflect.Map:
		return cloneReflectMap(val, visiting)
	case reflect.Pointer:
		return cloneReflectPointer(val, visiting)
	case reflect.Array:
		return cloneReflectArray(val, visiting)
	case reflect.Interface:
		return cloneReflectInterface(val, visiting)
	case reflect.Struct:
		return cloneReflectStruct(val, visiting)
	default:
		return val, nil
	}
}

func cloneDownloadConfig(cfg types.DownloadConfiguration) (types.DownloadConfiguration, error) {
	out := cfg
	if cfg.Throttling.Schedule != nil {
		out.Throttling.Schedule = make([]types.DlThrottlingMode, len(cfg.Throttling.Schedule))
		copy(out.Throttling.Schedule, cfg.Throttling.Schedule)
	}

	if cfg.BlockList.Sources != nil {
		cloned, err := cloneReflectValue(reflect.ValueOf(cfg.BlockList.Sources), make(map[visitKey]struct{}))
		if err != nil {
			return types.DownloadConfiguration{}, fmt.Errorf("clone BlockList.Sources: %w", err)
		}

		out.BlockList.Sources = cloned.Interface()
	}

	return out, nil
}

// GetDownloadConfiguration returns the current download configuration.
func (f *Fake) GetDownloadConfiguration(ctx context.Context) (types.DownloadConfiguration, error) {
	if err := f.checkError(ctx, "GetDownloadConfiguration"); err != nil {
		return types.DownloadConfiguration{}, err
	}

	f.mu.RLock()
	defer f.mu.RUnlock()

	return cloneDownloadConfig(f.downloadConfig)
}

// UpdateDownloadConfiguration replaces the stored download configuration and
// returns the updated value. Cyclic graphs in BlockList.Sources are rejected
// with an error without modifying stored state.
func (f *Fake) UpdateDownloadConfiguration(
	ctx context.Context,
	payload types.DownloadConfiguration,
) (types.DownloadConfiguration, error) {
	if err := f.checkError(ctx, "UpdateDownloadConfiguration"); err != nil {
		return types.DownloadConfiguration{}, err
	}

	stored, err := cloneDownloadConfig(payload)
	if err != nil {
		return types.DownloadConfiguration{}, err
	}

	returned, err := cloneDownloadConfig(stored)
	if err != nil {
		return types.DownloadConfiguration{}, err
	}

	f.mu.Lock()
	f.downloadConfig = stored
	f.mu.Unlock()

	return returned, nil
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

	now := f.now().UTC()

	f.mu.Lock()
	defer f.mu.Unlock()

	downloadDir := request.DownloadDirectory
	if downloadDir == "" {
		downloadDir = string(f.downloadConfig.DownloadDir)
	}

	f.nextDownloadID++
	taskID := f.nextDownloadID

	if len(request.DownloadURLs) == 0 {
		f.recordFailedDownloadLocked(types.DownloadTask{
			ID:                taskID,
			Name:              request.Filename,
			Error:             types.DownloadTaskErrorInvalidURL,
			CreatedTimestamp:  types.Timestamp{Time: now},
			DownloadDirectory: types.Base64Path(downloadDir),
		}, nil)

		return taskID, nil
	}

	f.executeDownloadLocked(taskID, request, downloadDir, now)

	return taskID, nil
}

func (f *Fake) recordFailedDownloadLocked(task types.DownloadTask, ownedFiles []ownedFile) {
	task.Type = types.DownloadTaskTypeHTTP
	task.Status = types.DownloadTaskStatusError
	task.IOPriority = types.DownloadTaskIOPriorityNormal
	f.downloadTasks[task.ID] = &downloadEntry{
		task:       task,
		ownedFiles: ownedFiles,
	}
}

func (f *Fake) downloadSingleURLLocked(
	rawURL, downloadDir string,
	request types.DownloadRequest,
	modTime uint64,
	task *types.DownloadTask,
) (ownedFile, string, int64, bool) {
	content, seeded := f.downloadURLData[rawURL]
	if !seeded {
		content = []byte("fake-download-content:" + rawURL)
	}

	urlHashes := f.downloadURLHashes[rawURL]

	filename := request.Filename
	if filename == "" {
		filename = filenameFromURL(rawURL)
	}

	if request.Hash != "" && !verifyDownloadHash(request.Hash, content, urlHashes) {
		task.Error = types.DownloadTaskErrorBadHash

		return ownedFile{}, filename, int64(len(content)), false
	}

	fileKey := joinFSKey(downloadDir, filename)
	if err := f.writeFileAtLocked(fileKey, content, detectContentType(filename), modTime, false); err != nil {
		task.Error = types.DownloadTaskErrorCtxFileError

		return ownedFile{}, filename, int64(len(content)), false
	}

	if len(urlHashes) > 0 {
		f.fsEntries[fileKey].hashes = cloneHashes(urlHashes)
	}

	owned := ownedFile{
		key:        fileKey,
		generation: f.fsEntries[fileKey].generation,
	}

	return owned, filename, int64(len(content)), true
}

func (f *Fake) executeDownloadLocked(
	taskID int64,
	request types.DownloadRequest,
	downloadDir string,
	now time.Time,
) {
	var totalSize int64

	ownedFiles := make([]ownedFile, 0, len(request.DownloadURLs))
	taskName := request.Filename
	modTime := unixUint64(now)

	for _, rawURL := range request.DownloadURLs {
		failedTask := types.DownloadTask{
			ID:                taskID,
			CreatedTimestamp:  types.Timestamp{Time: now},
			DownloadDirectory: types.Base64Path(downloadDir),
		}

		owned, filename, size, ok := f.downloadSingleURLLocked(rawURL, downloadDir, request, modTime, &failedTask)
		if taskName == "" {
			taskName = filename
		}

		if !ok {
			failedTask.Name = taskName
			failedTask.SizeBytes = size
			f.recordFailedDownloadLocked(failedTask, ownedFiles)

			return
		}

		ownedFiles = append(ownedFiles, owned)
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
		ownedFiles: ownedFiles,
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
// still owns in the in-memory filesystem (files overwritten later by a
// different seed or operation are left intact). Returns client.ErrTaskNotFound
// if the task does not exist.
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

	for _, owned := range entry.ownedFiles {
		if current, exists := f.fsEntries[owned.key]; exists && current.generation == owned.generation {
			f.removePathLocked(owned.key)
		}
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
