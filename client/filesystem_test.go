package client_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"github.com/onsi/gomega/ghttp"

	"github.com/nikolalohinski/free-go/client"
	"github.com/nikolalohinski/free-go/types"
)

var _ = Describe("filesystem", func() {
	var (
		freeboxClient client.Client

		server   *ghttp.Server
		endpoint = new(string)

		sessionToken = new(string)

		returnedErr = new(error)
	)
	BeforeEach(func() {
		server = ghttp.NewServer()
		DeferCleanup(server.Close)

		*endpoint = server.Addr()

		freeboxClient = Must(client.New(*endpoint, version)).
			WithAppID(appID).
			WithPrivateToken(privateToken)

		*sessionToken = setupLoginFlow(server)
	})
	Context("getting file info", func() {
		const filePath = "path/to/file"
		const filePathBase64 = "cGF0aC90by9maWxl"
		returnedFileInfo := new(types.FileInfo)
		JustBeforeEach(func() {
			*returnedFileInfo, *returnedErr = freeboxClient.GetFileInfo(context.Background(), filePath)
		})
		Context("default", func() {
			BeforeEach(func() {
				server.AppendHandlers(
					ghttp.CombineHandlers(
						ghttp.VerifyRequest(http.MethodGet, fmt.Sprintf("/api/%s/fs/info/%s", version, filePathBase64)),
						verifyAuth(*sessionToken),
						ghttp.RespondWith(http.StatusOK, `{
							"success": true,
							"result": {
    						    "type": "file",
    						    "index": 0,
    						    "link": false,
    						    "parent": "RnJlZWJveC9WTXM=",
    						    "modification": 1711657506,
    						    "hidden": false,
    						    "mimetype": "application/x-raw-disk-image",
    						    "name": "file",
    						    "path": "cGF0aC90by9maWxl",
    						    "size": 353773718
    						}
						}`),
					),
				)
			})
			It("should return the correct file info", func() {
				Expect(*returnedErr).To(BeNil())
				Expect(*returnedFileInfo).To(Equal(types.FileInfo{
					Type:         "file",
					Index:        0,
					Link:         false,
					Parent:       "Freebox/VMs",
					Modification: 1711657506,
					Hidden:       false,
					MimeType:     "application/x-raw-disk-image",
					Name:         "file",
					Path:         "path/to/file",
					SizeBytes:    353773718,
				}))
			})
		})
		Context("when the file does not exist", func() {
			BeforeEach(func() {
				server.AppendHandlers(
					ghttp.CombineHandlers(
						ghttp.VerifyRequest(http.MethodGet, fmt.Sprintf("/api/%s/fs/info/%s", version, filePathBase64)),
						verifyAuth(*sessionToken),
						ghttp.RespondWith(http.StatusOK, `{
							"msg": "Erreur lors de la récupération de la liste des fichiers : Le fichier n'existe pas",
							"success": false,
							"error_code": "path_not_found"
						}`),
					),
				)
			})
			It("should return the correct error", func() {
				Expect(*returnedErr).ToNot(BeNil())
				Expect(*returnedErr).To(Equal(client.ErrPathNotFound))
				Expect(client.ErrPathNotFound.Error()).To(Equal("path not found"))
			})
		})
		Context("when server fails to respond", func() {
			BeforeEach(func() {
				server.Close()
			})
			It("should return an error", func() {
				Expect(*returnedErr).ToNot(BeNil())
			})
		})
		Context("when the server returns an unexpected payload", func() {
			BeforeEach(func() {
				server.AppendHandlers(
					ghttp.CombineHandlers(
						ghttp.VerifyRequest(http.MethodGet, fmt.Sprintf("/api/%s/fs/info/%s", version, filePathBase64)),
						verifyAuth(*sessionToken),
						ghttp.RespondWith(http.StatusOK, `{
							"success": true,
							"result": [
								"foo"
							]
						}`),
					),
				)
			})
			It("should return an error", func() {
				Expect(*returnedErr).ToNot(BeNil())
			})
		})
	})
	Context("removing files", func() {
		var (
			filePaths       = []string{"path/to/file"}
			filePathsBase64 = []string{"cGF0aC90by9maWxl"}
			returnedTask    = new(types.FileSystemTask)
		)
		JustBeforeEach(func() {
			*returnedTask, *returnedErr = freeboxClient.RemoveFiles(context.Background(), filePaths)
		})
		Context("default", func() {
			BeforeEach(func() {
				server.AppendHandlers(
					ghttp.CombineHandlers(
						ghttp.VerifyRequest(http.MethodPost, fmt.Sprintf("/api/%s/fs/rm/", version)),
						ghttp.VerifyJSON(string(Must(json.Marshal(map[string][]string{
							"files": filePathsBase64,
						})))),
						verifyAuth(*sessionToken),
						ghttp.RespondWith(http.StatusOK, `{
							"success": true,
							"result": {
								"curr_bytes_done": 0,
								"total_bytes": 0,
								"nfiles_done": 0,
								"started_ts": 1711657904,
								"duration": 0,
								"done_ts": 0,
								"src": [
									"path/to/file"
								],
								"curr_bytes": 0,
								"type": "rm",
								"to": "",
								"id": 15,
								"nfiles": 0,
								"created_ts": 1711657904,
								"state": "running",
								"total_bytes_done": 0,
								"rate": 0,
								"from": "path/to/file",
								"dst": "",
								"eta": 0,
								"error": "none",
								"progress": 0
							}
						}`),
					),
				)
			})
			It("should return the task", func() {
				Expect(*returnedErr).To(BeNil())
				Expect(*returnedTask).To(Equal(types.FileSystemTask{
					ID:                            15,
					Type:                          types.FileTaskTypeRemove,
					State:                         types.FileTaskStateRunning,
					Error:                         types.FileTaskErrorNone,
					CurrentBytesDone:              0,
					TotalBytes:                    0,
					NumberFilesDone:               0,
					StartedTimestamp:              1711657904,
					DurationSeconds:               0,
					DoneTimestamp:                 0,
					CurrentBytes:                  0,
					To:                            "",
					NumberFiles:                   0,
					CreatedTimestamp:              1711657904,
					TotalBytesDone:                0,
					From:                          "path/to/file",
					ProcessingRate:                0,
					EstimatedTimeRemainingSeconds: 0,
					ProgressPercent:               0,
					Sources:                       []string{"path/to/file"},
					Destination:                   "",
				},
				))
			})
		})
		Context("when server fails to respond", func() {
			BeforeEach(func() {
				server.Close()
			})
			It("should return an error", func() {
				Expect(*returnedErr).ToNot(BeNil())
			})
		})
		Context("when the server returns an unexpected payload", func() {
			BeforeEach(func() {
				server.AppendHandlers(
					ghttp.CombineHandlers(
						ghttp.VerifyRequest(http.MethodPost, fmt.Sprintf("/api/%s/fs/rm/", version)),
						verifyAuth(*sessionToken),
						ghttp.RespondWith(http.StatusOK, `{
							"success": true,
							"result": [
								"foo"
							]
						}`),
					),
				)
			})
			It("should return an error", func() {
				Expect(*returnedErr).ToNot(BeNil())
			})
		})
	})
	Context("listing files", func() {
		const (
			dirPath       = "path/to/dir"
			dirPathBase64 = "cGF0aC90by9kaXI="
		)
		var (
			cancelBefore bool
			breakAfter   int
			cancelAfter  int

			files []types.FileInfo
			errs  []error
		)
		lsPath := fmt.Sprintf("/api/%s/fs/ls/%s", version, dirPathBase64)
		respondPage := func(query, cursor string, names ...string) http.HandlerFunc {
			entries := make([]string, 0, len(names))
			for _, name := range names {
				entries = append(entries, fmt.Sprintf(`{"type": "file", "name": %q}`, name))
			}
			result := fmt.Sprintf(`{"entries": [%s]}`, strings.Join(entries, ","))
			if cursor != "" {
				result = fmt.Sprintf(`{"entries": [%s], "cursor": %q}`, strings.Join(entries, ","), cursor)
			}

			return ghttp.CombineHandlers(
				ghttp.VerifyRequest(http.MethodGet, lsPath, query),
				verifyAuth(*sessionToken),
				ghttp.RespondWith(http.StatusOK, fmt.Sprintf(`{"success": true, "result": %s}`, result)),
			)
		}
		respondResult := func(result string) http.HandlerFunc {
			return ghttp.CombineHandlers(
				ghttp.VerifyRequest(http.MethodGet, lsPath, ""),
				verifyAuth(*sessionToken),
				ghttp.RespondWith(http.StatusOK, fmt.Sprintf(`{"success": true, "result": %s}`, result)),
			)
		}
		pageRequests := func() int {
			count := 0
			for _, request := range server.ReceivedRequests() {
				if request.URL.Path == lsPath {
					count++
				}
			}

			return count
		}
		names := func() []string {
			result := make([]string, 0, len(files))
			for _, file := range files {
				result = append(result, file.Name)
			}

			return result
		}
		BeforeEach(func() {
			cancelBefore, breakAfter, cancelAfter = false, 0, 0
			files, errs = nil, nil
		})
		JustBeforeEach(func(ctx SpecContext) {
			listCtx, cancelList := context.WithCancel(ctx)
			defer cancelList()
			if cancelBefore {
				cancelList()
			}
			for file, err := range freeboxClient.ListFiles(listCtx, dirPath) {
				if err != nil {
					errs = append(errs, err)

					continue
				}
				files = append(files, file)
				if len(files) == cancelAfter {
					cancelList()
				}
				if len(files) == breakAfter {
					break
				}
			}
		})
		Context("when the listing spans several pages and ends with an empty page", func() {
			BeforeEach(func() {
				server.AppendHandlers(
					ghttp.CombineHandlers(
						ghttp.VerifyRequest(http.MethodGet, lsPath, ""),
						verifyAuth(*sessionToken),
						ghttp.RespondWith(http.StatusOK, `{
						"success": true,
						"result": {
							"entries": [
								{"type": "file", "name": "foo.txt", "path": "cGF0aC90by9kaXIvZm9vLnR4dA==", "size": 1024, "index": 0, "link": false, "hidden": false, "modification": 1711657506, "mimetype": "text/plain", "parent": "cGF0aC90by9kaXI="}
							],
							"cursor": "eyJvZmZzZXQiOjF9+/="
						}
					}`),
					),
					ghttp.CombineHandlers(
						ghttp.VerifyRequest(http.MethodGet, lsPath, "cursor=eyJvZmZzZXQiOjF9%2B%2F%3D"),
						verifyAuth(*sessionToken),
						ghttp.RespondWith(http.StatusOK, `{
						"success": true,
						"result": {
							"entries": [
								{"type": "dir", "name": "subdir", "path": "cGF0aC90by9kaXIvc3ViZGly", "size": 0, "index": 1, "link": false, "hidden": false, "modification": 1711657506, "mimetype": "", "parent": "cGF0aC90by9kaXI="}
							],
							"cursor": "c2"
						}
					}`),
					),
					respondPage("cursor=c2", ""),
				)
			})
			It("should yield every file, passing each URL-encoded cursor after a question mark", func() {
				Expect(errs).To(BeEmpty())
				Expect(files).To(Equal([]types.FileInfo{
					{
						Type:         "file",
						Name:         "foo.txt",
						Path:         "path/to/dir/foo.txt",
						SizeBytes:    1024,
						Index:        0,
						Link:         false,
						Hidden:       false,
						Modification: 1711657506,
						MimeType:     "text/plain",
						Parent:       "path/to/dir",
					},
					{
						Type:         "dir",
						Name:         "subdir",
						Path:         "path/to/dir/subdir",
						SizeBytes:    0,
						Index:        1,
						Link:         false,
						Hidden:       false,
						Modification: 1711657506,
						MimeType:     "",
						Parent:       "path/to/dir",
					},
				}))
				Expect(pageRequests()).To(Equal(3))
			})
		})
		Context("when the listing fits in one page", func() {
			BeforeEach(func() {
				server.AppendHandlers(respondPage("", "", "a", "b"))
			})
			It("should yield every file from a single request", func() {
				Expect(errs).To(BeEmpty())
				Expect(names()).To(Equal([]string{"a", "b"}))
				Expect(pageRequests()).To(Equal(1))
			})
		})
		Context("when the last page carries an explicit null cursor", func() {
			BeforeEach(func() {
				server.AppendHandlers(respondResult(`{"entries": [{"type": "file", "name": "a"}], "cursor": null}`))
			})
			It("should treat it as the end of the listing", func() {
				Expect(errs).To(BeEmpty())
				Expect(names()).To(Equal([]string{"a"}))
				Expect(pageRequests()).To(Equal(1))
			})
		})
		Context("when the directory is empty", func() {
			BeforeEach(func() {
				server.AppendHandlers(respondPage("", ""))
			})
			It("should yield nothing", func() {
				Expect(errs).To(BeEmpty())
				Expect(files).To(BeEmpty())
				Expect(pageRequests()).To(Equal(1))
			})
		})
		Context("when the device lists the directory itself and its parent", func() {
			BeforeEach(func() {
				// Captured from fs/ls on API 16.1: "." and ".." come back as
				// ordinary entries, ahead of the entries of the directory.
				server.AppendHandlers(respondResult(`{
					"entries": [
						{"type": "dir", "index": 0, "link": false, "modification": 1796826236, "hidden": true, "mimetype": "inode/directory", "name": ".", "path": "L0Rpc3F1ZQ==", "size": 4096},
						{"type": "dir", "index": 1, "link": false, "modification": 1767222002, "hidden": true, "mimetype": "inode/directory", "name": "..", "path": "Lw==", "size": 60},
						{"type": "dir", "index": 2, "link": false, "modification": 1738194665, "hidden": true, "mimetype": "inode/directory", "name": ".fbxgrabberd", "path": "L0Rpc3F1ZS8uZmJ4Z3JhYmJlcmQ=", "size": 4096},
						{"type": "file", "index": 3, "link": false, "modification": 1738194665, "hidden": false, "mimetype": "text/plain", "name": "notes.txt", "path": "L0Rpc3F1ZS9ub3Rlcy50eHQ=", "size": 12}
					]
				}`))
			})
			It("should yield the entries of the directory only", func() {
				Expect(errs).To(BeEmpty())
				Expect(names()).To(Equal([]string{".fbxgrabberd", "notes.txt"}))
				Expect(pageRequests()).To(Equal(1))
			})
		})
		Context("when a dotfile is a real entry of the directory", func() {
			BeforeEach(func() {
				server.AppendHandlers(respondPage("", "", ".hidden.txt", ".thumbs", "a.txt"))
			})
			It("should yield every one of them", func() {
				Expect(errs).To(BeEmpty())
				Expect(names()).To(Equal([]string{".hidden.txt", ".thumbs", "a.txt"}))
				Expect(pageRequests()).To(Equal(1))
			})
		})
		Context("when the page holds nothing but the directory itself and its parent", func() {
			BeforeEach(func() {
				server.AppendHandlers(respondResult(`{"entries": [
					{"type": "dir", "hidden": true, "name": ".", "size": 4096},
					{"type": "dir", "hidden": true, "name": "..", "size": 60}
				]}`))
			})
			It("should yield nothing", func() {
				Expect(errs).To(BeEmpty())
				Expect(files).To(BeEmpty())
				Expect(pageRequests()).To(Equal(1))
			})
		})
		Context("when the first page carries only the dot entries", func() {
			BeforeEach(func() {
				server.AppendHandlers(
					respondResult(`{"entries": [{"type": "dir", "hidden": true, "name": "."}], "cursor": "c1"}`),
					respondPage("cursor=c1", "", "a", "b"),
				)
			})
			It("should yield the entries of the next page", func() {
				Expect(errs).To(BeEmpty())
				Expect(names()).To(Equal([]string{"a", "b"}))
				Expect(pageRequests()).To(Equal(2))
			})
		})
		Context("when the caller breaks out of the loop", func() {
			BeforeEach(func() {
				breakAfter = 1
				server.AppendHandlers(
					respondPage("", "c1", "a", "b"),
					respondPage("cursor=c1", "", "c"),
				)
			})
			It("should not request another page", func() {
				Expect(errs).To(BeEmpty())
				Expect(names()).To(Equal([]string{"a"}))
				Expect(pageRequests()).To(Equal(1))
			})
		})
		Context("when the context is canceled between pages", func() {
			BeforeEach(func() {
				cancelAfter = 1
				server.AppendHandlers(
					respondPage("", "c1", "a"),
					respondPage("cursor=c1", "", "b"),
				)
			})
			It("should yield the context error once without requesting the next page", func() {
				Expect(names()).To(Equal([]string{"a"}))
				Expect(errs).To(HaveLen(1))
				Expect(errs[0]).To(MatchError(context.Canceled))
				Expect(pageRequests()).To(Equal(1))
			})
		})
		Context("when the context is canceled before listing", func() {
			BeforeEach(func() {
				cancelBefore = true
			})
			It("should yield the context error without requesting a page", func() {
				Expect(files).To(BeEmpty())
				Expect(errs).To(HaveLen(1))
				Expect(errs[0]).To(MatchError(context.Canceled))
				Expect(pageRequests()).To(Equal(0))
			})
		})
		Context("when a later page fails", func() {
			BeforeEach(func() {
				server.AppendHandlers(
					respondPage("", "c1", "a"),
					ghttp.CombineHandlers(
						ghttp.VerifyRequest(http.MethodGet, lsPath, "cursor=c1"),
						verifyAuth(*sessionToken),
						ghttp.RespondWith(http.StatusOK, `{"success": false, "error_code": "internal_error", "msg": "boom"}`),
					),
				)
			})
			It("should yield the typed API error once and stop", func() {
				Expect(names()).To(Equal([]string{"a"}))
				Expect(errs).To(HaveLen(1))
				var apiErr *client.APIError
				Expect(errors.As(errs[0], &apiErr)).To(BeTrue())
				Expect(apiErr.Code).To(Equal("internal_error"))
				Expect(pageRequests()).To(Equal(2))
			})
		})
		Context("when a page returns the cursor it was requested with", func() {
			BeforeEach(func() {
				server.AppendHandlers(
					respondPage("", "c1", "a"),
					respondPage("cursor=c1", "c1", "b"),
				)
			})
			It("should yield one error naming the cursor without requesting it again", func() {
				Expect(names()).To(Equal([]string{"a", "b"}))
				Expect(errs).To(HaveLen(1))
				Expect(errs[0]).To(MatchError(ContainSubstring(`cursor "c1"`)))
				Expect(errs[0]).To(MatchError(ContainSubstring(`"path/to/dir"`)))
				Expect(pageRequests()).To(Equal(2))
			})
		})
		Context("when the cursors cycle back to an earlier one", func() {
			BeforeEach(func() {
				server.AppendHandlers(
					respondPage("", "c1", "a"),
					respondPage("cursor=c1", "c2", "b"),
					respondPage("cursor=c2", "c1", "c"),
				)
			})
			It("should yield one error naming the cursor without requesting it again", func() {
				Expect(names()).To(Equal([]string{"a", "b", "c"}))
				Expect(errs).To(HaveLen(1))
				Expect(errs[0]).To(MatchError(ContainSubstring(`cursor "c1"`)))
				Expect(pageRequests()).To(Equal(3))
			})
		})
		for _, result := range []string{`{}`, `{"cursor": "c1"}`, `{"entries": null}`, `null`} {
			Context(fmt.Sprintf("when the result %s has no entries list", result), func() {
				BeforeEach(func() {
					server.AppendHandlers(respondResult(result))
				})
				It("should yield an error once", func() {
					Expect(files).To(BeEmpty())
					Expect(errs).To(HaveLen(1))
					Expect(errs[0]).To(MatchError(ContainSubstring(fmt.Sprintf("received no entries array in the files listed at %q", dirPath))))
				})
			})
		}
		for result, message := range map[string]string{
			`{"entries": [{"name": "a"}, null]}`: `received a JSON "null" at "entries.1"`,
			`[]`:                                 `received a JSON "array" at ""`,
			`"files"`:                            `received a JSON "string" at ""`,
			`42`:                                 `received a JSON "number" at ""`,
			`{"entries": {}}`:                    `received a JSON "object" at "entries"`,
			`{"entries": [1]}`:                   `received a JSON "number" at "entries`, // Go 1.25+ appends the index
		} {
			Context(fmt.Sprintf("when the result %s has the wrong shape", result), func() {
				BeforeEach(func() {
					server.AppendHandlers(respondResult(result))
				})
				It("should yield an error naming the location once", func() {
					Expect(files).To(BeEmpty())
					Expect(errs).To(HaveLen(1))
					Expect(errs[0]).To(MatchError(ContainSubstring(message)))
				})
			})
		}
		Context("when the result is missing", func() {
			BeforeEach(func() {
				server.AppendHandlers(ghttp.CombineHandlers(
					ghttp.VerifyRequest(http.MethodGet, lsPath, ""),
					verifyAuth(*sessionToken),
					ghttp.RespondWith(http.StatusOK, `{"success": true}`),
				))
			})
			It("should yield an error once", func() {
				Expect(files).To(BeEmpty())
				Expect(errs).To(HaveLen(1))
			})
		})
		Context("when the directory does not exist", func() {
			BeforeEach(func() {
				server.AppendHandlers(ghttp.CombineHandlers(
					ghttp.VerifyRequest(http.MethodGet, lsPath, ""),
					verifyAuth(*sessionToken),
					ghttp.RespondWith(http.StatusOK, `{"success":false,"error_code":"path_not_found","msg":"not found"}`),
				))
			})
			It("should yield ErrPathNotFound once", func() {
				Expect(files).To(BeEmpty())
				Expect(errs).To(HaveLen(1))
				Expect(errs[0]).To(MatchError(client.ErrPathNotFound))
			})
		})
		Context("when the server fails to respond", func() {
			BeforeEach(func() {
				server.Close()
			})
			It("should yield an error once", func() {
				Expect(files).To(BeEmpty())
				Expect(errs).To(HaveLen(1))
			})
		})
	})
	Context("updating filesystem task", func() {
		const identifier int64 = 42
		returnedTask := new(types.FileSystemTask)
		JustBeforeEach(func(ctx SpecContext) {
			*returnedTask, *returnedErr = freeboxClient.UpdateFileSystemTask(ctx, identifier, types.FileSytemTaskUpdate{
				State: types.FileTaskStatePaused,
			})
		})
		Context("default", func() {
			BeforeEach(func() {
				server.AppendHandlers(
					ghttp.CombineHandlers(
						ghttp.VerifyRequest(http.MethodPut, fmt.Sprintf("/api/%s/fs/tasks/%d", version, identifier)),
						verifyAuth(*sessionToken),
						ghttp.RespondWith(http.StatusOK, `{
							"success": true,
							"result": {
								"curr_bytes_done": 0,
								"total_bytes": 0,
								"nfiles_done": 1,
								"started_ts": 1712862825,
								"duration": 0,
								"done_ts": 1712862825,
								"src": [
									"Freebox/Other/free-go.svg"
								],
								"curr_bytes": 0,
								"type": "rm",
								"to": "",
								"id": 6,
								"nfiles": 1,
								"created_ts": 1712862825,
								"state": "done",
								"total_bytes_done": 0,
								"rate": 0,
								"from": "Freebox/Other/free-go.svg",
								"dst": "",
								"eta": 0,
								"error": "none",
								"progress": 100
							}
						}`),
					),
				)
			})
			It("should return the correct file info", func() {
				Expect(*returnedErr).To(BeNil())
				Expect(*returnedTask).To(Equal(types.FileSystemTask{
					ID:                            6,
					Type:                          types.FileTaskTypeRemove,
					State:                         types.FileTaskStateDone,
					Error:                         types.FileTaskErrorNone,
					CurrentBytesDone:              0,
					TotalBytes:                    0,
					NumberFilesDone:               1,
					StartedTimestamp:              1712862825,
					DurationSeconds:               0,
					DoneTimestamp:                 1712862825,
					CurrentBytes:                  0,
					To:                            "",
					NumberFiles:                   1,
					CreatedTimestamp:              1712862825,
					TotalBytesDone:                0,
					From:                          "Freebox/Other/free-go.svg",
					ProcessingRate:                0,
					EstimatedTimeRemainingSeconds: 0,
					ProgressPercent:               100,
					Sources: []string{
						"Freebox/Other/free-go.svg",
					},
					Destination: "",
				}))
			})
		})
		Context("when server fails to respond", func() {
			BeforeEach(func() {
				server.Close()
			})
			It("should return an error", func() {
				Expect(*returnedErr).ToNot(BeNil())
			})
		})
		Context("when the server returns an unexpected payload", func() {
			BeforeEach(func() {
				server.AppendHandlers(
					ghttp.CombineHandlers(
						ghttp.VerifyRequest(http.MethodPut, fmt.Sprintf("/api/%s/fs/tasks/%d", version, identifier)),
						verifyAuth(*sessionToken),
						ghttp.RespondWith(http.StatusOK, `{
							"success": true,
							"result": [
								"foo"
							]
						}`),
					),
				)
			})
			It("should return an error", func() {
				Expect(*returnedErr).ToNot(BeNil())
			})
		})
	})
	Context("getting filesystem task", func() {
		const identifier int64 = 42
		returnedTask := new(types.FileSystemTask)
		JustBeforeEach(func() {
			*returnedTask, *returnedErr = freeboxClient.GetFileSystemTask(context.Background(), identifier)
		})
		Context("default", func() {
			BeforeEach(func() {
				server.AppendHandlers(
					ghttp.CombineHandlers(
						ghttp.VerifyRequest(http.MethodGet, fmt.Sprintf("/api/%s/fs/tasks/%d", version, identifier)),
						verifyAuth(*sessionToken),
						ghttp.RespondWith(http.StatusOK, `{
							"success": true,
							"result": {
								"curr_bytes_done": 0,
								"total_bytes": 0,
								"nfiles_done": 1,
								"started_ts": 1712862825,
								"duration": 0,
								"done_ts": 1712862825,
								"src": [
									"Freebox/Other/free-go.svg"
								],
								"curr_bytes": 0,
								"type": "rm",
								"to": "",
								"id": 6,
								"nfiles": 1,
								"created_ts": 1712862825,
								"state": "done",
								"total_bytes_done": 0,
								"rate": 0,
								"from": "Freebox/Other/free-go.svg",
								"dst": "",
								"eta": 0,
								"error": "none",
								"progress": 100
							}
						}`),
					),
				)
			})
			It("should return the correct file info", func() {
				Expect(*returnedErr).To(BeNil())
				Expect(*returnedTask).To(Equal(types.FileSystemTask{
					ID:                            6,
					Type:                          types.FileTaskTypeRemove,
					State:                         types.FileTaskStateDone,
					Error:                         types.FileTaskErrorNone,
					CurrentBytesDone:              0,
					TotalBytes:                    0,
					NumberFilesDone:               1,
					StartedTimestamp:              1712862825,
					DurationSeconds:               0,
					DoneTimestamp:                 1712862825,
					CurrentBytes:                  0,
					To:                            "",
					NumberFiles:                   1,
					CreatedTimestamp:              1712862825,
					TotalBytesDone:                0,
					From:                          "Freebox/Other/free-go.svg",
					ProcessingRate:                0,
					EstimatedTimeRemainingSeconds: 0,
					ProgressPercent:               100,
					Sources: []string{
						"Freebox/Other/free-go.svg",
					},
					Destination: "",
				}))
			})
		})
		Context("when server fails to respond", func() {
			BeforeEach(func() {
				server.Close()
			})
			It("should return an error", func() {
				Expect(*returnedErr).ToNot(BeNil())
			})
		})
		Context("when the server returns an unexpected payload", func() {
			BeforeEach(func() {
				server.AppendHandlers(
					ghttp.CombineHandlers(
						ghttp.VerifyRequest(http.MethodGet, fmt.Sprintf("/api/%s/fs/tasks/%d", version, identifier)),
						verifyAuth(*sessionToken),
						ghttp.RespondWith(http.StatusOK, `{
							"success": true,
							"result": [
								"foo"
							]
						}`),
					),
				)
			})
			It("should return an error", func() {
				Expect(*returnedErr).ToNot(BeNil())
			})
		})
	})
	Context("listing filesystem task", func() {
		returnedTasks := new([]types.FileSystemTask)
		JustBeforeEach(func(ctx SpecContext) {
			*returnedTasks, *returnedErr = freeboxClient.ListFileSystemTasks(ctx)
		})
		Context("default", func() {
			BeforeEach(func() {
				server.AppendHandlers(
					ghttp.CombineHandlers(
						ghttp.VerifyRequest(http.MethodGet, fmt.Sprintf("/api/%s/fs/tasks/", version)),
						verifyAuth(*sessionToken),
						ghttp.RespondWith(http.StatusOK, `{
							"success": true,
							"result": [
								{
									"curr_bytes_done": 0,
									"total_bytes": 0,
									"nfiles_done": 0,
									"started_ts": 1355834253,
									"duration": 3,
									"done_ts": 0,
									"curr_bytes": 0,
									"type": "extract",
									"to": "oxygennosvg/128x128/mimetypes/application_x_nzb.png",
									"id": 12,
									"nfiles": 0,
									"created_ts": 1355834253,
									"state": "paused",
									"total_bytes_done": 0,
									"from": "/Disque dur/tests/oxygennosvg.tar.gz",
									"rate": 0,
									"eta": 0,
									"error": "none",
									"progress": 0,
									"src": [
										"/Disque dur/tests/oxygennosvg.tar.gz"
									],
									"dst": "/Disque dur/tests/oxygennosvg"
								},
								{
									"id": 11,
									"curr_bytes_done": 0,
									"total_bytes": 0,
									"nfiles_done": 0,
									"started_ts": 1355834187,
									"duration": 0,
									"done_ts": 1355834187,
									"curr_bytes": 0,
									"type": "rm",
									"to": "",
									"nfiles": 0,
									"created_ts": 1355834187,
									"state": "done",
									"total_bytes_done": 0,
									"from": "/Disque dur/test/testiso.1.iso",
									"rate": 0,
									"eta": 0,
									"error": "none",
									"progress": 100,
									"src": [
										"/Disque dur/test/testiso.1.iso"
									]
								}
							]
						}`),
					),
				)
			})
			It("should return the correct file info", func() {
				Expect(*returnedErr).To(BeNil())
				Expect(*returnedTasks).To(ConsistOf(
					Equal(types.FileSystemTask{
						ID:                            12,
						Type:                          "extract",
						State:                         "paused",
						Error:                         "none",
						CurrentBytesDone:              0,
						TotalBytes:                    0,
						NumberFilesDone:               0,
						StartedTimestamp:              1355834253,
						DurationSeconds:               3,
						DoneTimestamp:                 0,
						CurrentBytes:                  0,
						To:                            "oxygennosvg/128x128/mimetypes/application_x_nzb.png",
						NumberFiles:                   0,
						CreatedTimestamp:              1355834253,
						TotalBytesDone:                0,
						From:                          "/Disque dur/tests/oxygennosvg.tar.gz",
						ProcessingRate:                0,
						EstimatedTimeRemainingSeconds: 0,
						ProgressPercent:               0,
						Sources: []string{
							"/Disque dur/tests/oxygennosvg.tar.gz",
						},
						Destination: "/Disque dur/tests/oxygennosvg",
					}),
					Equal(types.FileSystemTask{
						ID:                            11,
						Type:                          "rm",
						State:                         "done",
						Error:                         "none",
						CurrentBytesDone:              0,
						TotalBytes:                    0,
						NumberFilesDone:               0,
						StartedTimestamp:              1355834187,
						DurationSeconds:               0,
						DoneTimestamp:                 1355834187,
						CurrentBytes:                  0,
						To:                            "",
						NumberFiles:                   0,
						CreatedTimestamp:              1355834187,
						TotalBytesDone:                0,
						From:                          "/Disque dur/test/testiso.1.iso",
						ProcessingRate:                0,
						EstimatedTimeRemainingSeconds: 0,
						ProgressPercent:               100,
						Sources: []string{
							"/Disque dur/test/testiso.1.iso",
						},
						Destination: "",
					}),
				))
			})
		})
		Context("when server fails to respond", func() {
			BeforeEach(func() {
				server.Close()
			})
			It("should return an error", func() {
				Expect(*returnedErr).ToNot(BeNil())
			})
		})
		Context("when the server returns an unexpected payload", func() {
			BeforeEach(func() {
				server.AppendHandlers(
					ghttp.CombineHandlers(
						ghttp.VerifyRequest(http.MethodGet, fmt.Sprintf("/api/%s/fs/tasks/", version)),
						verifyAuth(*sessionToken),
						ghttp.RespondWith(http.StatusOK, `{
							"success": true,
							"result": "a string"
						}`),
					),
				)
			})
			It("should return an error", func() {
				Expect(*returnedErr).ToNot(BeNil())
			})
		})
	})
	Context("deleting filesystem task", func() {
		const identifier int64 = 42
		JustBeforeEach(func(ctx SpecContext) {
			*returnedErr = freeboxClient.DeleteFileSystemTask(ctx, identifier)
		})
		Context("default", func() {
			BeforeEach(func() {
				server.AppendHandlers(
					ghttp.CombineHandlers(
						ghttp.VerifyRequest(http.MethodDelete, fmt.Sprintf("/api/%s/fs/tasks/%d", version, identifier)),
						verifyAuth(*sessionToken),
						ghttp.RespondWith(http.StatusOK, `{
							"success": true
						}`),
					),
				)
			})
			It("should return the correct file info", func() {
				Expect(*returnedErr).To(BeNil())
			})
		})
		Context("when server fails to respond", func() {
			BeforeEach(func() {
				server.Close()
			})
			It("should return an error", func() {
				Expect(*returnedErr).ToNot(BeNil())
			})
		})
		Context("when the server returns an unexpected payload", func() {
			BeforeEach(func() {
				server.AppendHandlers(
					ghttp.CombineHandlers(
						ghttp.VerifyRequest(http.MethodDelete, fmt.Sprintf("/api/%s/fs/tasks/%d", version, identifier)),
						verifyAuth(*sessionToken),
						ghttp.RespondWith(http.StatusOK, `{
							"success": false
						}`),
					),
				)
			})
			It("should return an error", func() {
				Expect(*returnedErr).ToNot(BeNil())
			})
		})
	})
	Context("get a file", func() {
		var (
			path         = "path/to/file"
			returnedFile = new(types.File)
		)
		JustBeforeEach(func(ctx SpecContext) {
			*returnedFile, *returnedErr = freeboxClient.GetFile(ctx, path)
		})
		Context("default", func() {
			BeforeEach(func() {
				server.AppendHandlers(
					ghttp.CombineHandlers(
						ghttp.VerifyRequest(http.MethodGet, fmt.Sprintf("/api/%s/dl/cGF0aC90by9maWxl", version)),
						verifyAuth(*sessionToken),
						ghttp.RespondWith(http.StatusOK, `the-content`, http.Header{
							"Content-Type":        []string{"application/octet-stream"},
							"Content-Disposition": []string{`attachment; filename="file"`},
						}),
					),
				)
			})
			It("should return the task", func() {
				Expect(*returnedErr).To(BeNil())
				Expect(returnedFile.ContentType).To(Equal("application/octet-stream"))
				Expect(returnedFile.FileName).To(Equal("file"))
				Expect(io.ReadAll(returnedFile.Content)).To(BeEquivalentTo([]byte("the-content")))
			})
		})
		Context("when the server does not mention content disposition", func() {
			BeforeEach(func() {
				server.AppendHandlers(
					ghttp.CombineHandlers(
						ghttp.VerifyRequest(http.MethodGet, fmt.Sprintf("/api/%s/dl/cGF0aC90by9maWxl", version)),
						verifyAuth(*sessionToken),
						ghttp.RespondWith(http.StatusOK, `content`, http.Header{
							"Content-Type": []string{"application/octet-stream"},
						}),
					),
				)
			})
			It("should return an error", func() {
				Expect(*returnedErr).To(BeNil())
				Expect(returnedFile.ContentType).To(Equal("application/octet-stream"))
				Expect(returnedFile.FileName).To(BeEmpty())
			})
		})
		Context("when the server does not mention content type", func() {
			BeforeEach(func() {
				server.AppendHandlers(
					ghttp.CombineHandlers(
						ghttp.VerifyRequest(http.MethodGet, fmt.Sprintf("/api/%s/dl/cGF0aC90by9maWxl", version)),
						verifyAuth(*sessionToken),
						ghttp.RespondWith(http.StatusOK, `content`, http.Header{
							"Content-Type":        []string{},
							"Content-Disposition": []string{`attachment; filename="file"`},
						}),
					),
				)
			})
			It("should return an error", func() {
				Expect(*returnedErr).To(BeNil())
				Expect(returnedFile.ContentType).To(BeEmpty())
				Expect(returnedFile.FileName).To(Equal("file"))
			})
		})
		Context("when server fails to respond", func() {
			BeforeEach(func() {
				server.Close()
			})
			It("should return an error", func() {
				Expect(*returnedErr).ToNot(BeNil())
			})
		})
		Context("when the server returns an unexpected payload", func() {
			BeforeEach(func() {
				server.AppendHandlers(
					ghttp.CombineHandlers(
						ghttp.VerifyRequest(http.MethodGet, fmt.Sprintf("/api/%s/dl/cGF0aC90by9maWxl", version)),
						verifyAuth(*sessionToken),
						ghttp.RespondWith(http.StatusBadRequest, `bad request`),
					),
				)
			})
			It("should return an error", func() {
				Expect(*returnedErr).ToNot(BeNil())
			})
		})
	})
	Context("creating a directory", func() {
		var (
			parent       = "path/to/parent"
			name         = "folder"
			returnedPath = new(string)
		)
		JustBeforeEach(func() {
			*returnedPath, *returnedErr = freeboxClient.CreateDirectory(context.Background(), parent, name)
		})
		Context("default", func() {
			BeforeEach(func() {
				server.AppendHandlers(
					ghttp.CombineHandlers(
						ghttp.VerifyRequest(http.MethodPost, fmt.Sprintf("/api/%s/fs/mkdir/", version)),
						ghttp.VerifyJSON(`{
							"parent": "cGF0aC90by9wYXJlbnQ=",
							"dirname": "folder"
						}`),
						verifyAuth(*sessionToken),
						ghttp.RespondWith(http.StatusOK, `{
							"success": true,
							"result": "cGF0aC90by9wYXJlbnQvZm9sZGVy"
						}`),
					),
				)
			})
			It("should return the task", func() {
				Expect(*returnedErr).To(BeNil())
				Expect(*returnedPath).To(Equal("path/to/parent/folder"))
			})
		})
		Context("when the folder already exists", func() {
			BeforeEach(func() {
				server.AppendHandlers(
					ghttp.CombineHandlers(
						ghttp.VerifyRequest(http.MethodPost, fmt.Sprintf("/api/%s/fs/mkdir/", version)),
						verifyAuth(*sessionToken),
						ghttp.RespondWith(http.StatusOK, `{
							"msg": "Erreur lors de la création du dossier: Le fichier existe déjà",
							"success": false,
							"error_code": "destination_conflict"
						}`),
					),
				)
			})
			It("should return the correct error", func() {
				Expect(*returnedErr).ToNot(BeNil())
				Expect(*returnedErr).To(Equal(client.ErrDestinationConflict))
			})
		})
		Context("when server fails to respond", func() {
			BeforeEach(func() {
				server.Close()
			})
			It("should return an error", func() {
				Expect(*returnedErr).ToNot(BeNil())
			})
		})
		Context("when the server returns an unexpected payload", func() {
			BeforeEach(func() {
				server.AppendHandlers(
					ghttp.CombineHandlers(
						ghttp.VerifyRequest(http.MethodPost, fmt.Sprintf("/api/%s/fs/mkdir/", version)),
						verifyAuth(*sessionToken),
						ghttp.RespondWith(http.StatusOK, `{
							"success": true,
							"result": [
								"foo"
							]
						}`),
					),
				)
			})
			It("should return an error", func() {
				Expect(*returnedErr).ToNot(BeNil())
			})
		})
	})
	Context("hash a file", func() {
		const path = "path/to/file"

		var (
			returnedTask = new(types.FileSystemTask)
			returnedErr  = new(error)
		)

		JustBeforeEach(func(ctx context.Context) {
			*returnedTask, *returnedErr = freeboxClient.AddHashFileTask(ctx, types.HashPayload{
				HashType: types.HashTypeSHA256,
				Path:     path,
			})
		})
		Context("default", func() {
			BeforeEach(func() {
				server.AppendHandlers(
					ghttp.CombineHandlers(
						ghttp.VerifyRequest(http.MethodPost, fmt.Sprintf("/api/%s/fs/hash/", version)),
						ghttp.VerifyJSON(`{
							"hash_type": "sha256",
							"src": "cGF0aC90by9maWxl"
						}`),
						verifyAuth(*sessionToken),
						ghttp.RespondWith(http.StatusOK, `{
							"success": true,
							"result": {
								"id": 1234
							}
						}`),
					),
				)
			})
			It("should return the task", func() {
				Expect(*returnedErr).To(BeNil())
				Expect(*&returnedTask.ID).To(BeEquivalentTo(1234))
			})
		})
		Context("when server fails to respond", func() {
			BeforeEach(func() {
				server.Close()
			})
			It("should return an error", func() {
				Expect(*returnedErr).ToNot(BeNil())
			})
		})
		Context("when the server returns an unexpected payload", func() {
			BeforeEach(func() {
				server.AppendHandlers(
					ghttp.CombineHandlers(
						ghttp.VerifyRequest(http.MethodPost, fmt.Sprintf("/api/%s/fs/hash/", version)),
						verifyAuth(*sessionToken),
						ghttp.RespondWith(http.StatusOK, `{
							"success": true,
							"result": [
								"foo"
							]
						}`),
					),
				)
			})
			It("should return an error", func() {
				Expect(*returnedErr).ToNot(BeNil())
			})
		})
	})
	Context("copy files", func() {
		const (
			path1 = "path/to/file1"
			path2 = "path/to/file2"
			dest  = "path/to/dest"
		)

		var (
			returnedTask = new(types.FileSystemTask)
			returnedErr  = new(error)
		)

		JustBeforeEach(func(ctx context.Context) {
			*returnedTask, *returnedErr = freeboxClient.CopyFiles(ctx, []string{path1, path2}, dest, types.FileCopyModeSkip)
		})
		Context("default", func() {
			BeforeEach(func() {
				server.AppendHandlers(
					ghttp.CombineHandlers(
						ghttp.VerifyRequest(http.MethodPost, fmt.Sprintf("/api/%s/fs/cp/", version)),
						ghttp.VerifyJSON(`{
							"dst": "cGF0aC90by9kZXN0",
							"files": [
								"cGF0aC90by9maWxlMQ==",
								"cGF0aC90by9maWxlMg=="
							],
							"mode": "skip"
						}`),
						verifyAuth(*sessionToken),
						ghttp.RespondWith(http.StatusOK, `{
							"success": true,
							"result": {
								"id": 1234
							}
						}`),
					),
				)
			})
			It("should return the task", func() {
				Expect(*returnedErr).To(BeNil())
				Expect(*&returnedTask.ID).To(BeEquivalentTo(1234))
			})
		})
		Context("when server fails to respond", func() {
			BeforeEach(func() {
				server.Close()
			})
			It("should return an error", func() {
				Expect(*returnedErr).ToNot(BeNil())
			})
		})
		Context("when the server returns an unexpected payload", func() {
			BeforeEach(func() {
				server.AppendHandlers(
					ghttp.CombineHandlers(
						ghttp.VerifyRequest(http.MethodPost, fmt.Sprintf("/api/%s/fs/cp/", version)),
						verifyAuth(*sessionToken),
						ghttp.RespondWith(http.StatusOK, `{
							"success": true,
							"result": [
								"foo"
							]
						}`),
					),
				)
			})
			It("should return an error", func() {
				Expect(*returnedErr).ToNot(BeNil())
			})
		})
	})
	Context("move files", func() {
		const (
			path1 = "path/to/file1"
			path2 = "path/to/file2"
			dest  = "path/to/dest"
		)

		var (
			returnedTask = new(types.FileSystemTask)
			returnedErr  = new(error)
		)

		JustBeforeEach(func(ctx context.Context) {
			*returnedTask, *returnedErr = freeboxClient.MoveFiles(ctx, []string{path1, path2}, dest, types.FileMoveModeSkip)
		})
		Context("default", func() {
			BeforeEach(func() {
				server.AppendHandlers(
					ghttp.CombineHandlers(
						ghttp.VerifyRequest(http.MethodPost, fmt.Sprintf("/api/%s/fs/mv/", version)),
						ghttp.VerifyJSON(`{
							"dst": "cGF0aC90by9kZXN0",
							"files": [
								"cGF0aC90by9maWxlMQ==",
								"cGF0aC90by9maWxlMg=="
							],
							"mode": "skip"
						}`),
						verifyAuth(*sessionToken),
						ghttp.RespondWith(http.StatusOK, `{
							"success": true,
							"result": {
								"id": 1234
							}
						}`),
					),
				)
			})
			It("should return the task", func() {
				Expect(*returnedErr).To(BeNil())
				Expect(*&returnedTask.ID).To(BeEquivalentTo(1234))
			})
		})
		Context("when server fails to respond", func() {
			BeforeEach(func() {
				server.Close()
			})
			It("should return an error", func() {
				Expect(*returnedErr).ToNot(BeNil())
			})
		})
		Context("when the server returns an unexpected payload", func() {
			BeforeEach(func() {
				server.AppendHandlers(
					ghttp.CombineHandlers(
						ghttp.VerifyRequest(http.MethodPost, fmt.Sprintf("/api/%s/fs/mv/", version)),
						verifyAuth(*sessionToken),
						ghttp.RespondWith(http.StatusOK, `{
							"success": true,
							"result": [
								"foo"
							]
						}`),
					),
				)
			})
			It("should return an error", func() {
				Expect(*returnedErr).ToNot(BeNil())
			})
		})
	})
	Context("get a hash result", func() {
		const path = "path/to/file"

		var (
			hashResult  = new(string)
			returnedErr = new(error)
		)

		JustBeforeEach(func(ctx context.Context) {
			*hashResult, *returnedErr = freeboxClient.GetHashResult(ctx, 1234)
		})
		Context("default", func() {
			BeforeEach(func() {
				server.AppendHandlers(
					ghttp.CombineHandlers(
						ghttp.VerifyRequest(http.MethodGet, fmt.Sprintf("/api/%s/fs/tasks/1234/hash/", version)),
						verifyAuth(*sessionToken),
						ghttp.RespondWith(http.StatusOK, `{
							"success": true,
							"result": "the-hash-result"
						}`),
					),
				)
			})
			It("should return the task", func() {
				Expect(*returnedErr).To(BeNil())
				Expect(*hashResult).To(BeEquivalentTo("the-hash-result"))
			})
		})
		Context("when server fails to respond", func() {
			BeforeEach(func() {
				server.Close()
			})
			It("should return an error", func() {
				Expect(*returnedErr).ToNot(BeNil())
			})
		})
		Context("when the server returns an unexpected payload", func() {
			BeforeEach(func() {
				server.AppendHandlers(
					ghttp.CombineHandlers(
						ghttp.VerifyRequest(http.MethodGet, fmt.Sprintf("/api/%s/fs/tasks/1234/hash/", version)),
						verifyAuth(*sessionToken),
						ghttp.RespondWith(http.StatusOK, `{
							"success": true,
							"result": [
								"foo"
							]
						}`),
					),
				)
			})
			It("should return an error", func() {
				Expect(*returnedErr).ToNot(BeNil())
			})
		})
	})
	Context("ExtractFile", func() {
		returnedTask := new(types.FileSystemTask)

		JustBeforeEach(func(ctx SpecContext) {
			*returnedTask, *returnedErr = freeboxClient.ExtractFile(ctx, types.ExtractFilePayload{
				Src:       "src",
				Dst:       "dst",
				Overwrite: true,
			})
		})

		Context("default", func() {
			BeforeEach(func() {
				server.AppendHandlers(
					ghttp.CombineHandlers(
						ghttp.VerifyRequest(http.MethodPost, fmt.Sprintf("/api/%s/fs/extract/", version)),
						verifyAuth(*sessionToken),
						ghttp.VerifyJSON(`{
							"src": "L3NyYw==",
							"dst": "L2RzdA==",
							"password": "",
							"delete_archive": false,
							"overwrite": true
						}`),
						ghttp.RespondWith(http.StatusOK, `{
							"success": true,
							"result": {
								"id": 48,
								"type": "extract",
								"state": "running",
								"error": "none",
								"curr_bytes_done": 0,
								"total_bytes": 0,
								"nfiles_done": 0,
								"started_ts": 1355842252,
								"duration": 0,
								"done_ts": 0,
								"curr_bytes": 0,
								"to": "/Disque dur/old_hdd",
								"nfiles": 0,
								"created_ts": 1355842252,
								"total_bytes_done": 0,
								"from": "/Disque dur/old_hdd/testiso.1.iso",
								"rate": 0,
								"eta": 0,
								"progress": 0
							}
						}`),
					),
				)
			})

			It("should return the task", func() {
				Expect(*returnedErr).To(BeNil())
				Expect(*returnedTask).To(Equal(types.FileSystemTask{
					ID:                            48,
					Type:                          "extract",
					State:                         "running",
					Error:                         "none",
					CurrentBytesDone:              0,
					TotalBytes:                    0,
					NumberFilesDone:               0,
					StartedTimestamp:              1355842252,
					DurationSeconds:               0,
					DoneTimestamp:                 0,
					CurrentBytes:                  0,
					To:                            "/Disque dur/old_hdd",
					NumberFiles:                   0,
					CreatedTimestamp:              1355842252,
					TotalBytesDone:                0,
					From:                          "/Disque dur/old_hdd/testiso.1.iso",
					ProcessingRate:                0,
					EstimatedTimeRemainingSeconds: 0,
					ProgressPercent:               0,
				}))
			})
		})

		Context("when server fails to respond", func() {
			BeforeEach(func() {
				server.Close()
			})

			It("should return an error", func() {
				Expect(*returnedErr).ToNot(BeNil())
			})
		})

		Context("when the server returns an unexpected payload", func() {
			BeforeEach(func() {
				server.AppendHandlers(
					ghttp.CombineHandlers(
						ghttp.VerifyRequest(http.MethodPost, fmt.Sprintf("/api/%s/fs/extract/", version)),
						verifyAuth(*sessionToken),
						ghttp.RespondWith(http.StatusOK, `{
							"success": true,
							"result": [
								"foo"
							]
						}`),
					),
				)
			})

			It("should return an error", func() {
				Expect(*returnedErr).ToNot(BeNil())
			})
		})
	})
})
