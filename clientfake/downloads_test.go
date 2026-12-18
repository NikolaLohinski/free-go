package clientfake_test

import (
	"encoding/json"
	"io"

	"github.com/nikolalohinski/free-go/client"
	"github.com/nikolalohinski/free-go/clientfake"
	"github.com/nikolalohinski/free-go/types"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
)

var _ = Describe("Downloads", func() {
	var fake *clientfake.Fake

	BeforeEach(func(_ SpecContext) {
		fake = clientfake.New()
	})

	It("gets, updates, and seeds download configuration", func(ctx SpecContext) {
		cfg, err := fake.GetDownloadConfiguration(ctx)
		Expect(err).NotTo(HaveOccurred())
		Expect(cfg.MaxDownloadingTasks).To(Equal(5))

		cfg.MaxDownloadingTasks = 10
		cfg.Throttling.Schedule = []types.DlThrottlingMode{types.DlThrottlingModeNormal}
		updated, err := fake.UpdateDownloadConfiguration(ctx, cfg)
		Expect(err).NotTo(HaveOccurred())
		Expect(updated.MaxDownloadingTasks).To(Equal(10))

		cfg.MaxDownloadingTasks = 2
		Expect(fake.SeedDownloadConfiguration(cfg)).To(Succeed())
		seeded, err := fake.GetDownloadConfiguration(ctx)
		Expect(err).NotTo(HaveOccurred())
		Expect(seeded.MaxDownloadingTasks).To(Equal(2))
	})

	It("deep-clones BlockList.Sources across seed, update, and get", func(ctx SpecContext) {
		inputSources := []any{
			map[string]any{
				"url":  "https://example.com/list1.txt",
				"tags": []string{"ads", "trackers"},
			},
		}

		cfg := types.DownloadConfiguration{
			MaxDownloadingTasks: 3,
			BlockList:           types.DlBlockListConfig{Sources: inputSources},
		}

		updated, err := fake.UpdateDownloadConfiguration(ctx, cfg)
		Expect(err).NotTo(HaveOccurred())

		// Mutate the input after UpdateDownloadConfiguration.
		inputEntry := inputSources[0].(map[string]any)
		inputEntry["url"] = "https://mutated-input.example.com"
		inputEntry["tags"].([]string)[0] = "mutated-input-tag"

		// Mutate the returned copy from UpdateDownloadConfiguration.
		updatedEntry := updated.BlockList.Sources.([]any)[0].(map[string]any)
		updatedEntry["url"] = "https://mutated-return.example.com"
		updatedEntry["tags"].([]string)[1] = "mutated-return-tag"

		fetched, err := fake.GetDownloadConfiguration(ctx)
		Expect(err).NotTo(HaveOccurred())
		fetchedEntry := fetched.BlockList.Sources.([]any)[0].(map[string]any)
		Expect(fetchedEntry["url"]).To(Equal("https://example.com/list1.txt"))
		Expect(fetchedEntry["tags"]).To(Equal([]string{"ads", "trackers"}))

		// Mutate the returned copy from GetDownloadConfiguration and verify stored state is unaffected.
		fetchedEntry["url"] = "https://mutated-get.example.com"
		refetched, err := fake.GetDownloadConfiguration(ctx)
		Expect(err).NotTo(HaveOccurred())
		Expect(refetched.BlockList.Sources.([]any)[0].(map[string]any)["url"]).To(Equal("https://example.com/list1.txt"))

		// Verify SeedDownloadConfiguration also clones input slices.
		seededSources := []string{"https://example.com/seed.txt"}
		Expect(fake.SeedDownloadConfiguration(types.DownloadConfiguration{
			BlockList: types.DlBlockListConfig{Sources: seededSources},
		})).To(Succeed())
		seededSources[0] = "https://mutated-seed.example.com"

		afterSeed, err := fake.GetDownloadConfiguration(ctx)
		Expect(err).NotTo(HaveOccurred())
		Expect(afterSeed.BlockList.Sources).To(Equal([]string{"https://example.com/seed.txt"}))

		// Verify []map[string]string deep-cloning.
		mapSlice := []map[string]string{{"url": "https://example.com/a.txt"}}
		updatedMapSlice, err := fake.UpdateDownloadConfiguration(ctx, types.DownloadConfiguration{
			BlockList: types.DlBlockListConfig{Sources: mapSlice},
		})
		Expect(err).NotTo(HaveOccurred())
		mapSlice[0]["url"] = "https://mutated-input.example.com"
		updatedMapSlice.BlockList.Sources.([]map[string]string)[0]["url"] = "https://mutated-return.example.com"

		fetchedMapSlice, err := fake.GetDownloadConfiguration(ctx)
		Expect(err).NotTo(HaveOccurred())
		Expect(fetchedMapSlice.BlockList.Sources).To(Equal([]map[string]string{{"url": "https://example.com/a.txt"}}))

		// Verify json.RawMessage deep-cloning and exact type preservation.
		rawInput := json.RawMessage(`["https://example.com/raw.txt"]`)
		updatedRaw, err := fake.UpdateDownloadConfiguration(ctx, types.DownloadConfiguration{
			BlockList: types.DlBlockListConfig{Sources: rawInput},
		})
		Expect(err).NotTo(HaveOccurred())
		rawInput[0] = 'X'
		updatedRaw.BlockList.Sources.(json.RawMessage)[0] = 'Y'

		fetchedRaw, err := fake.GetDownloadConfiguration(ctx)
		Expect(err).NotTo(HaveOccurred())
		Expect(fetchedRaw.BlockList.Sources).To(Equal(json.RawMessage(`["https://example.com/raw.txt"]`)))

		// Verify typed nil values remain typed nil rather than becoming empty collections.
		Expect(fake.SeedDownloadConfiguration(types.DownloadConfiguration{
			BlockList: types.DlBlockListConfig{Sources: ([]any)(nil)},
		})).To(Succeed())
		fetchedNilSlice, err := fake.GetDownloadConfiguration(ctx)
		Expect(err).NotTo(HaveOccurred())
		typedNilSlice, ok := fetchedNilSlice.BlockList.Sources.([]any)
		Expect(ok).To(BeTrue())
		Expect(typedNilSlice).To(BeNil())

		Expect(fake.SeedDownloadConfiguration(types.DownloadConfiguration{
			BlockList: types.DlBlockListConfig{Sources: (map[string]any)(nil)},
		})).To(Succeed())
		fetchedNilMap, err := fake.GetDownloadConfiguration(ctx)
		Expect(err).NotTo(HaveOccurred())
		typedNilMap, ok := fetchedNilMap.BlockList.Sources.(map[string]any)
		Expect(ok).To(BeTrue())
		Expect(typedNilMap).To(BeNil())

		// Verify defined pointer types preserve their exact dynamic type and isolate mutations.
		type namedSourcesPtr *[]string

		ptrSlice := []string{"https://example.com/ptr.txt"}
		inputPtr := namedSourcesPtr(&ptrSlice)
		updatedPtr, err := fake.UpdateDownloadConfiguration(ctx, types.DownloadConfiguration{
			BlockList: types.DlBlockListConfig{Sources: inputPtr},
		})
		Expect(err).NotTo(HaveOccurred())

		ptrSlice[0] = "https://mutated-input-ptr.example.com"
		returnedPtr, ok := updatedPtr.BlockList.Sources.(namedSourcesPtr)
		Expect(ok).To(BeTrue())
		(*returnedPtr)[0] = "https://mutated-return-ptr.example.com"

		fetchedPtrCfg, err := fake.GetDownloadConfiguration(ctx)
		Expect(err).NotTo(HaveOccurred())
		fetchedPtr, ok := fetchedPtrCfg.BlockList.Sources.(namedSourcesPtr)
		Expect(ok).To(BeTrue())
		Expect(*fetchedPtr).To(Equal([]string{"https://example.com/ptr.txt"}))

		// Verify exported fields promoted through unexported embedded structs are deep-cloned.
		type unexportedEmbedded struct {
			Items []string
		}

		type promotedSources struct {
			unexportedEmbedded
		}

		embeddedInput := promotedSources{
			unexportedEmbedded: unexportedEmbedded{
				Items: []string{"https://example.com/promoted.txt"},
			},
		}
		updatedEmbedded, err := fake.UpdateDownloadConfiguration(ctx, types.DownloadConfiguration{
			BlockList: types.DlBlockListConfig{Sources: embeddedInput},
		})
		Expect(err).NotTo(HaveOccurred())

		embeddedInput.Items[0] = "https://mutated-input-embedded.example.com"
		updatedEmbedded.BlockList.Sources.(promotedSources).Items[0] = "https://mutated-return-embedded.example.com"

		fetchedEmbeddedCfg, err := fake.GetDownloadConfiguration(ctx)
		Expect(err).NotTo(HaveOccurred())
		Expect(fetchedEmbeddedCfg.BlockList.Sources.(promotedSources).Items).To(Equal([]string{"https://example.com/promoted.txt"}))

		// Verify shadowed exported fields on embedded structs are also deep-cloned.
		type BaseSources struct {
			URLs []string `json:"default_urls"`
		}

		type ShadowedSources struct {
			BaseSources
			URLs []string `json:"urls"`
		}

		shadowedInput := ShadowedSources{
			BaseSources: BaseSources{
				URLs: []string{"https://example.com/default.txt"},
			},
			URLs: []string{"https://example.com/override.txt"},
		}
		updatedShadowed, err := fake.UpdateDownloadConfiguration(ctx, types.DownloadConfiguration{
			BlockList: types.DlBlockListConfig{Sources: shadowedInput},
		})
		Expect(err).NotTo(HaveOccurred())

		shadowedInput.BaseSources.URLs[0] = "https://mutated-input-base.example.com"
		shadowedInput.URLs[0] = "https://mutated-input-outer.example.com"
		returnedShadowed := updatedShadowed.BlockList.Sources.(ShadowedSources)
		returnedShadowed.BaseSources.URLs[0] = "https://mutated-return-base.example.com"
		returnedShadowed.URLs[0] = "https://mutated-return-outer.example.com"

		fetchedShadowedCfg, err := fake.GetDownloadConfiguration(ctx)
		Expect(err).NotTo(HaveOccurred())
		fetchedShadowed := fetchedShadowedCfg.BlockList.Sources.(ShadowedSources)
		Expect(fetchedShadowed.BaseSources.URLs).To(Equal([]string{"https://example.com/default.txt"}))
		Expect(fetchedShadowed.URLs).To(Equal([]string{"https://example.com/override.txt"}))
	})

	It("isolates unexported embedded pointer promoted slices and rejects cyclic BlockList.Sources graphs", func(ctx SpecContext) {
		type hiddenPtrBase struct {
			Tags []string
		}
		type embeddedPtrSources struct {
			*hiddenPtrBase
		}

		input := embeddedPtrSources{
			hiddenPtrBase: &hiddenPtrBase{Tags: []string{"ads", "malware"}},
		}

		updated, err := fake.UpdateDownloadConfiguration(ctx, types.DownloadConfiguration{
			MaxDownloadingTasks: 7,
			BlockList:           types.DlBlockListConfig{Sources: input},
		})
		Expect(err).NotTo(HaveOccurred())

		// Mutate input's promoted slice through the unexported embedded pointer.
		input.Tags[0] = "mutated-input"

		// Mutate output's promoted slice through the unexported embedded pointer.
		returned := updated.BlockList.Sources.(embeddedPtrSources)
		returned.Tags[1] = "mutated-return"

		fetched, err := fake.GetDownloadConfiguration(ctx)
		Expect(err).NotTo(HaveOccurred())
		fetchedSources := fetched.BlockList.Sources.(embeddedPtrSources)
		Expect(fetchedSources.Tags).To(Equal([]string{"ads", "malware"}))

		// Cyclic map graph returns a clean error without panicking or mutating stored state.
		cyclicMap := map[string]any{}
		cyclicMap["self"] = cyclicMap
		_, err = fake.UpdateDownloadConfiguration(ctx, types.DownloadConfiguration{
			MaxDownloadingTasks: 99,
			BlockList:           types.DlBlockListConfig{Sources: cyclicMap},
		})
		Expect(err).To(HaveOccurred())
		Expect(err.Error()).To(ContainSubstring("cyclic"))

		// Cyclic pointer graph returns a clean error without panicking.
		type node struct {
			Next *node
		}
		cyclicNode := &node{}
		cyclicNode.Next = cyclicNode
		_, err = fake.UpdateDownloadConfiguration(ctx, types.DownloadConfiguration{
			MaxDownloadingTasks: 99,
			BlockList:           types.DlBlockListConfig{Sources: cyclicNode},
		})
		Expect(err).To(HaveOccurred())
		Expect(err.Error()).To(ContainSubstring("cyclic"))

		// Cyclic slice graph returns a clean error without panicking.
		cyclicSlice := make([]any, 1)
		cyclicSlice[0] = cyclicSlice
		_, err = fake.UpdateDownloadConfiguration(ctx, types.DownloadConfiguration{
			MaxDownloadingTasks: 99,
			BlockList:           types.DlBlockListConfig{Sources: cyclicSlice},
		})
		Expect(err).To(HaveOccurred())
		Expect(err.Error()).To(ContainSubstring("cyclic"))

		// SeedDownloadConfiguration with cyclic graph returns an error and preserves stored config.
		err = fake.SeedDownloadConfiguration(types.DownloadConfiguration{
			MaxDownloadingTasks: 88,
			BlockList:           types.DlBlockListConfig{Sources: cyclicMap},
		})
		Expect(err).To(HaveOccurred())
		Expect(err.Error()).To(ContainSubstring("cyclic"))

		afterCycles, err := fake.GetDownloadConfiguration(ctx)
		Expect(err).NotTo(HaveOccurred())
		Expect(afterCycles.MaxDownloadingTasks).To(Equal(7))

		// Acyclic sub-slice sharing a backing array (valid JSON: [null,[null]]) must succeed.
		acyclicSubSlice := make([]any, 2)
		acyclicSubSlice[1] = acyclicSubSlice[:1]
		updatedSub, err := fake.UpdateDownloadConfiguration(ctx, types.DownloadConfiguration{
			MaxDownloadingTasks: 11,
			BlockList:           types.DlBlockListConfig{Sources: acyclicSubSlice},
		})
		Expect(err).NotTo(HaveOccurred())
		acyclicSubSlice[0] = "mutated-input"
		Expect(updatedSub.BlockList.Sources.([]any)[0]).To(BeNil())
		Expect(updatedSub.BlockList.Sources.([]any)[1]).To(Equal([]any{nil}))

		acyclicSeed := make([]any, 2)
		acyclicSeed[1] = acyclicSeed[:1]
		Expect(fake.SeedDownloadConfiguration(types.DownloadConfiguration{
			MaxDownloadingTasks: 12,
			BlockList:           types.DlBlockListConfig{Sources: acyclicSeed},
		})).To(Succeed())
		seededSub, err := fake.GetDownloadConfiguration(ctx)
		Expect(err).NotTo(HaveOccurred())
		Expect(seededSub.MaxDownloadingTasks).To(Equal(12))
		Expect(seededSub.BlockList.Sources.([]any)[1]).To(Equal([]any{nil}))
	})

	It("retains ownership of files written by earlier URLs when a later URL fails so EraseDownloadTask removes them", func(ctx SpecContext) {
		fake.SeedDownloadURL("https://example.com/first.bin", []byte("first-payload"))
		fake.SeedDownloadURL("https://example.com/blocked.bin", []byte("second-payload"))
		fake.SeedDirectory("/Freebox/multi/blocked.bin")

		taskID, err := fake.AddDownloadTask(ctx, types.DownloadRequest{
			DownloadURLs: []string{
				"https://example.com/first.bin",
				"https://example.com/blocked.bin",
			},
			DownloadDirectory: "/Freebox/multi",
		})
		Expect(err).NotTo(HaveOccurred())

		task, err := fake.GetDownloadTask(ctx, taskID)
		Expect(err).NotTo(HaveOccurred())
		Expect(task.Status).To(BeEquivalentTo(types.DownloadTaskStatusError))
		Expect(task.Error).To(Equal(types.DownloadTaskErrorCtxFileError))

		// First URL's file was written before the second URL failed.
		_, err = fake.GetFileInfo(ctx, "/Freebox/multi/first.bin")
		Expect(err).NotTo(HaveOccurred())

		// Erasing the failed task must remove the first URL's written file while keeping the directory.
		Expect(fake.EraseDownloadTask(ctx, taskID)).To(Succeed())
		_, err = fake.GetFileInfo(ctx, "/Freebox/multi/first.bin")
		Expect(err).To(Equal(client.ErrPathNotFound))
		dirInfo, err := fake.GetFileInfo(ctx, "/Freebox/multi/blocked.bin")
		Expect(err).NotTo(HaveOccurred())
		Expect(dirInfo.Type).To(Equal(types.FileTypeDirectory))
	})

	It("preserves a later re-seeded file when erasing an earlier download task at the same path", func(ctx SpecContext) {
		fake.SeedDownloadURL("https://example.com/shared.bin", []byte("download-A"))
		taskA, err := fake.AddDownloadTask(ctx, types.DownloadRequest{
			DownloadURLs:      []string{"https://example.com/shared.bin"},
			DownloadDirectory: "/Freebox/dl",
		})
		Expect(err).NotTo(HaveOccurred())

		// Overwrite the same path with a later seed B.
		fake.SeedFile("/Freebox/dl/shared.bin", []byte("seeded-B"), "application/octet-stream")

		// Erasing download A must remove task A without removing B.
		Expect(fake.EraseDownloadTask(ctx, taskA)).To(Succeed())

		file, err := fake.GetFile(ctx, "/Freebox/dl/shared.bin")
		Expect(err).NotTo(HaveOccurred())
		Expect(io.ReadAll(file.Content)).To(Equal([]byte("seeded-B")))
	})

	It("validates requests, verifies seeded hashes, and distinguishes Delete vs Erase", func(ctx SpecContext) {
		_, err := fake.AddDownloadTask(ctx, types.DownloadRequest{
			DownloadURLs: []string{"https://example.com/a", "https://example.com/b"},
			Filename:     "single.bin",
		})
		Expect(err).To(HaveOccurred())

		_, err = fake.AddDownloadTask(ctx, types.DownloadRequest{
			DownloadURLs: []string{"https://example.com/a"},
			Recursive:    true,
			Hash:         "sha256:abc",
		})
		Expect(err).To(HaveOccurred())

		emptyID, err := fake.AddDownloadTask(ctx, types.DownloadRequest{})
		Expect(err).NotTo(HaveOccurred())
		emptyTask, err := fake.GetDownloadTask(ctx, emptyID)
		Expect(err).NotTo(HaveOccurred())
		Expect(emptyTask.Status).To(BeEquivalentTo(types.DownloadTaskStatusError))
		Expect(emptyTask.Error).To(Equal(types.DownloadTaskErrorInvalidURL))

		const url = "https://example.com/images/os.img"
		fake.SeedDownloadURLWithHashes(url, []byte("disk-image-bytes"), map[types.HashType]string{
			types.HashTypeSHA256: "0123456789abcdef",
		})

		badID, err := fake.AddDownloadTask(ctx, types.DownloadRequest{
			DownloadURLs:      []string{url},
			DownloadDirectory: "/Freebox/dl",
			Hash:              "sha256:wrong",
		})
		Expect(err).NotTo(HaveOccurred())
		badTask, err := fake.GetDownloadTask(ctx, badID)
		Expect(err).NotTo(HaveOccurred())
		Expect(badTask.Status).To(BeEquivalentTo(types.DownloadTaskStatusError))
		Expect(badTask.Error).To(Equal(types.DownloadTaskErrorBadHash))

		okID, err := fake.AddDownloadTask(ctx, types.DownloadRequest{
			DownloadURLs:      []string{url},
			DownloadDirectory: "/Freebox/dl",
			Hash:              "sha256:0123456789abcdef",
		})
		Expect(err).NotTo(HaveOccurred())
		okTask, err := fake.GetDownloadTask(ctx, okID)
		Expect(err).NotTo(HaveOccurred())
		Expect(okTask.Status).To(BeEquivalentTo(types.DownloadTaskStatusDone))
		Expect(okTask.Name).To(Equal("os.img"))

		file, err := fake.GetFile(ctx, "/Freebox/dl/os.img")
		Expect(err).NotTo(HaveOccurred())
		Expect(io.ReadAll(file.Content)).To(Equal([]byte("disk-image-bytes")))

		hashTask, err := fake.AddHashFileTask(ctx, types.HashPayload{
			Path:     types.Base64Path("/Freebox/dl/os.img"),
			HashType: types.HashTypeSHA256,
		})
		Expect(err).NotTo(HaveOccurred())
		Expect(fake.GetHashResult(ctx, hashTask.ID)).To(Equal("0123456789abcdef"))

		Expect(fake.UpdateDownloadTask(ctx, okID, types.DownloadTaskUpdate{
			Status:     types.DownloadTaskStatusStopped,
			IOPriority: types.DownloadTaskIOPriorityHigh,
		})).To(Succeed())

		Expect(fake.DeleteDownloadTask(ctx, okID)).To(Succeed())
		_, err = fake.GetDownloadTask(ctx, okID)
		Expect(err).To(Equal(client.ErrTaskNotFound))
		_, err = fake.GetFileInfo(ctx, "/Freebox/dl/os.img")
		Expect(err).NotTo(HaveOccurred())

		fake.SeedDownloadURL("https://example.com/erase.bin", []byte("bye"))
		eraseID, err := fake.AddDownloadTask(ctx, types.DownloadRequest{
			DownloadURLs:      []string{"https://example.com/erase.bin"},
			DownloadDirectory: "/Freebox/dl",
		})
		Expect(err).NotTo(HaveOccurred())
		Expect(fake.EraseDownloadTask(ctx, eraseID)).To(Succeed())
		_, err = fake.GetFileInfo(ctx, "/Freebox/dl/erase.bin")
		Expect(err).To(Equal(client.ErrPathNotFound))

		Expect(fake.DeleteDownloadTask(ctx, 9999)).To(Equal(client.ErrTaskNotFound))
		Expect(fake.EraseDownloadTask(ctx, 9999)).To(Equal(client.ErrTaskNotFound))
		Expect(fake.UpdateDownloadTask(ctx, 9999, types.DownloadTaskUpdate{})).To(Equal(client.ErrTaskNotFound))

		tasks, err := fake.ListDownloadTasks(ctx)
		Expect(err).NotTo(HaveOccurred())
		Expect(tasks).To(HaveLen(2))
	})
})
