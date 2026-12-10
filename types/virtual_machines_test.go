package types_test

import (
	"encoding/json"

	"github.com/nikolalohinski/free-go/types"
	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	. "github.com/onsi/gomega/gstruct"
)

var _ = Describe("virtual machines", func() {
	returnedErr := new(error)
	Context("json unmarshal of VirtualMachinesInfo", func() {
		var (
			payload []byte

			info *types.VirtualMachinesInfo
		)
		BeforeEach(func() {
			payload = make([]byte, 0)

			info = new(types.VirtualMachinesInfo)
		})
		JustBeforeEach(func() {
			*returnedErr = json.Unmarshal(payload, info)
		})
		Context("when sata_ports is an empty object", func() {
			BeforeEach(func() {
				payload = []byte(`{
					"usb_used": false,
					"sata_used": false,
					"sata_ports": {},
					"used_memory": 2048,
					"usb_ports": ["usb-external-type-a"],
					"used_cpus": 2,
					"total_memory": 2048,
					"total_cpus": 2
				}`)
			})
			It("should unmarshal sata_ports as a non-nil empty slice", func() {
				Expect(*returnedErr).To(BeNil())
				Expect(info.SATAPorts).ToNot(BeNil())
				Expect(*info).To(Equal(types.VirtualMachinesInfo{
					USBUsed:     false,
					SATAUsed:    false,
					SATAPorts:   []string{},
					UsedMemory:  2048,
					USBPorts:    []string{"usb-external-type-a"},
					UsedCPUs:    2,
					TotalMemory: 2048,
					TotalCPUs:   2,
				}))
			})
		})
		Context("when sata_ports is a list of strings", func() {
			BeforeEach(func() {
				payload = []byte(`{
					"sata_ports": ["sata-internal-p0", "sata-internal-p1"]
				}`)
			})
			It("should return the sata ports", func() {
				Expect(*returnedErr).To(BeNil())
				Expect(info.SATAPorts).To(Equal([]string{"sata-internal-p0", "sata-internal-p1"}))
			})
		})
		Context("when sata_ports is an empty array", func() {
			BeforeEach(func() {
				payload = []byte(`{
					"sata_ports": []
				}`)
			})
			It("should return a non-nil empty slice", func() {
				Expect(*returnedErr).To(BeNil())
				Expect(info.SATAPorts).ToNot(BeNil())
				Expect(info.SATAPorts).To(Equal([]string{}))
			})
		})
		Context("when usb_ports is an empty object", func() {
			BeforeEach(func() {
				payload = []byte(`{
					"usb_ports": {}
				}`)
			})
			It("should unmarshal usb_ports as a non-nil empty slice", func() {
				Expect(*returnedErr).To(BeNil())
				Expect(info.USBPorts).ToNot(BeNil())
				Expect(info.USBPorts).To(Equal([]string{}))
			})
		})
		Context("when usb_ports is a list of strings", func() {
			BeforeEach(func() {
				payload = []byte(`{
					"usb_ports": ["usb-external-type-a", "usb-external-type-c"]
				}`)
			})
			It("should return the usb ports", func() {
				Expect(*returnedErr).To(BeNil())
				Expect(info.USBPorts).To(Equal([]string{"usb-external-type-a", "usb-external-type-c"}))
			})
		})
		Context("when usb_ports is an empty array", func() {
			BeforeEach(func() {
				payload = []byte(`{
					"usb_ports": []
				}`)
			})
			It("should return a non-nil empty slice", func() {
				Expect(*returnedErr).To(BeNil())
				Expect(info.USBPorts).ToNot(BeNil())
				Expect(info.USBPorts).To(Equal([]string{}))
			})
		})
		Context("when sata_ports and usb_ports are omitted", func() {
			BeforeEach(func() {
				payload = []byte(`{
					"total_cpus": 2
				}`)
			})
			It("should leave nil fields nil without error", func() {
				Expect(*returnedErr).To(BeNil())
				Expect(info.SATAPorts).To(BeNil())
				Expect(info.USBPorts).To(BeNil())
				Expect(info.TotalCPUs).To(Equal(int64(2)))
			})
			Context("on a pre-populated struct", func() {
				BeforeEach(func() {
					info.SATAPorts = []string{"sata-existing"}
					info.USBPorts = []string{"usb-existing"}
				})
				It("should preserve the existing port slices untouched", func() {
					Expect(*returnedErr).To(BeNil())
					Expect(info.SATAPorts).To(Equal([]string{"sata-existing"}))
					Expect(info.USBPorts).To(Equal([]string{"usb-existing"}))
				})
			})
		})
		Context("when sata_ports is a non-empty object", func() {
			BeforeEach(func() {
				payload = []byte(`{
					"sata_ports": {"port": "sata-0"}
				}`)
			})
			It("should return an error", func() {
				Expect(*returnedErr).ToNot(BeNil())
			})
		})
		Context("when usb_ports is a non-empty object", func() {
			BeforeEach(func() {
				payload = []byte(`{
					"usb_ports": {"port": "usb-0"}
				}`)
			})
			It("should return an error", func() {
				Expect(*returnedErr).ToNot(BeNil())
			})
		})
		Context("when sata_ports and usb_ports are explicitly null", func() {
			BeforeEach(func() {
				info.SATAPorts = []string{"sata-existing"}
				info.USBPorts = []string{"usb-existing"}
				payload = []byte(`{
					"sata_ports": null,
					"usb_ports": null
				}`)
			})
			It("should set both fields to nil without error", func() {
				Expect(*returnedErr).To(BeNil())
				Expect(info.SATAPorts).To(BeNil())
				Expect(info.USBPorts).To(BeNil())
			})
		})
		Context("when sata_ports is a list of non-strings", func() {
			BeforeEach(func() {
				payload = []byte(`{
					"sata_ports": [1, 2]
				}`)
			})
			It("should return an error", func() {
				Expect(*returnedErr).ToNot(BeNil())
			})
		})
		Context("when sata_ports is a list containing null", func() {
			BeforeEach(func() {
				payload = []byte(`{
					"sata_ports": [null]
				}`)
			})
			It("should return an error", func() {
				Expect(*returnedErr).ToNot(BeNil())
			})
		})
		Context("when usb_ports is a list containing null", func() {
			BeforeEach(func() {
				payload = []byte(`{
					"usb_ports": ["usb-0", null]
				}`)
			})
			It("should return an error", func() {
				Expect(*returnedErr).ToNot(BeNil())
			})
		})
		Context("when sata_ports is an unexpected type", func() {
			BeforeEach(func() {
				payload = []byte(`{
					"sata_ports": 123
				}`)
			})
			It("should return an error", func() {
				Expect(*returnedErr).ToNot(BeNil())
			})
		})
		Context("when sata_ports is a string", func() {
			BeforeEach(func() {
				payload = []byte(`{
					"sata_ports": "sata-0"
				}`)
			})
			It("should return an error", func() {
				Expect(*returnedErr).ToNot(BeNil())
			})
		})
		Context("when payload is malformed json", func() {
			JustBeforeEach(func() {
				*returnedErr = (&types.VirtualMachinesInfo{}).UnmarshalJSON([]byte(`{`))
			})
			It("should return an error", func() {
				Expect(*returnedErr).ToNot(BeNil())
			})
		})
	})
	Context("json marshal round-trip of VirtualMachinesInfo ports", func() {
		It("should marshal nil port slices to null", func() {
			var info types.VirtualMachinesInfo
			Expect(json.Unmarshal([]byte(`{"sata_ports": null, "usb_ports": null}`), &info)).To(Succeed())
			Expect(info.SATAPorts).To(BeNil())
			Expect(info.USBPorts).To(BeNil())

			raw, err := json.Marshal(info)
			Expect(err).To(BeNil())

			var decoded map[string]json.RawMessage
			Expect(json.Unmarshal(raw, &decoded)).To(Succeed())
			Expect(string(decoded["sata_ports"])).To(Equal("null"))
			Expect(string(decoded["usb_ports"])).To(Equal("null"))
		})
		It("should marshal non-nil empty port slices from {} to []", func() {
			var info types.VirtualMachinesInfo
			Expect(json.Unmarshal([]byte(`{"sata_ports": {}, "usb_ports": {}}`), &info)).To(Succeed())
			Expect(info.SATAPorts).ToNot(BeNil())
			Expect(info.SATAPorts).To(BeEmpty())
			Expect(info.USBPorts).ToNot(BeNil())
			Expect(info.USBPorts).To(BeEmpty())

			raw, err := json.Marshal(info)
			Expect(err).To(BeNil())

			var decoded map[string]json.RawMessage
			Expect(json.Unmarshal(raw, &decoded)).To(Succeed())
			Expect(string(decoded["sata_ports"])).To(Equal("[]"))
			Expect(string(decoded["usb_ports"])).To(Equal("[]"))
		})
	})
	Context("json unmarshal of bind_usb_ports in the VirtualMachine object", func() {
		var (
			payload []byte

			virtualMachine *types.VirtualMachine
		)
		BeforeEach(func() {
			payload = make([]byte, 0)

			virtualMachine = new(types.VirtualMachine)
		})
		JustBeforeEach(func() {
			*returnedErr = json.Unmarshal(payload, virtualMachine)
		})
		Context("when bind_usb_ports is an empty string", func() {
			BeforeEach(func() {
				payload = []byte(`{
					"bind_usb_ports": ""
				}`)
			})
			It("should return the correct usb port binds", func() {
				Expect(*returnedErr).To(BeNil())
				Expect((*virtualMachine)).To(MatchFields(IgnoreExtras, Fields{
					"VirtualMachinePayload": MatchFields(IgnoreExtras, Fields{
						"BindUSBPorts": BeEmpty(),
					}),
				}))
			})
		})
		Context("when bind_usb_ports is a string with content", func() {
			BeforeEach(func() {
				payload = []byte(`{
					"bind_usb_ports": "error"
				}`)
			})
			It("should return an error", func() {
				Expect(*returnedErr).ToNot(BeNil())
			})
		})
		Context("when bind_usb_ports is a a list of strings", func() {
			BeforeEach(func() {
				payload = []byte(`{
					"bind_usb_ports": ["foo", "bar"]
				}`)
			})
			It("should return the correct usb port binds", func() {
				Expect(*returnedErr).To(BeNil())
				Expect((*virtualMachine)).To(MatchFields(IgnoreExtras, Fields{
					"VirtualMachinePayload": MatchFields(IgnoreExtras, Fields{
						"BindUSBPorts": Equal(types.BindUSBPorts{"foo", "bar"}),
					}),
				}))
			})
		})
		Context("when bind_usb_ports is a list of integers", func() {
			BeforeEach(func() {
				payload = []byte(`{
					"bind_usb_ports": [1, 2]
				}`)
			})
			It("should return an error", func() {
				Expect(*returnedErr).ToNot(BeNil())
			})
		})
		Context("when bind_usb_ports is neither a list of strings nor a string", func() {
			BeforeEach(func() {
				payload = []byte(`{
					"bind_usb_ports": 1
				}`)
			})
			It("should return an error", func() {
				Expect(*returnedErr).ToNot(BeNil())
			})
		})
		Context("when bind_usb_ports is an invalid json", func() {
			JustBeforeEach(func() {
				*returnedErr = (&types.BindUSBPorts{}).UnmarshalJSON([]byte(`{`))
			})
			It("should return an error", func() {
				Expect(*returnedErr).ToNot(BeNil())
			})
		})
	})
	Context("json marshal of a Base64Path", func() {
		var (
			result []byte

			path = types.Base64Path("/tmp/example/")
		)
		JustBeforeEach(func() {
			result, *returnedErr = json.Marshal(path)
		})

		It("should return the correct usb port binds", func() {
			Expect(*returnedErr).To(BeNil())
			Expect(string(result)).To(Equal("\"L3RtcC9leGFtcGxlLw==\""))
		})
	})
	Context("json unmarshal of a Base64Path", func() {
		var (
			payload []byte

			encodedPath *types.Base64Path
		)
		BeforeEach(func() {
			payload = make([]byte, 0)

			encodedPath = new(types.Base64Path)
		})
		JustBeforeEach(func() {
			*returnedErr = json.Unmarshal(payload, encodedPath)
		})
		Context("when cd_path is a base64 encoded string", func() {
			BeforeEach(func() {
				payload = []byte(`"L0ZyZWVib3gvcGF0aC90by9pbWFnZQ=="`)
			})
			It("should return the correct object", func() {
				Expect(*returnedErr).To(BeNil())
				Expect((*encodedPath)).To(Equal(types.Base64Path("/Freebox/path/to/image")))
			})
		})
		Context("when cd_path is a string but is not base64 encoded", func() {
			BeforeEach(func() {
				payload = []byte(`"\nà@"`)
			})
			It("should return an error", func() {
				Expect(*returnedErr).ToNot(BeNil())
			})
		})
		Context("when cd_path is not a string", func() {
			BeforeEach(func() {
				payload = []byte(`123`)
			})
			It("should return an error", func() {
				Expect(*returnedErr).ToNot(BeNil())
			})
		})
	})
})
