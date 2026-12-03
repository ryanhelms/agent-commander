import Foundation
import Virtualization

// This configuration-only increment is unwired. The caller must supply
// kernel and initramfs locations from a future trusted resolver; a URL does
// not authenticate the bytes, guest, worker, lease or project. This builder
// neither validates the framework configuration nor starts a virtual machine.
// The returned framework object is mutable: a future owner must prevent or
// detect changes and verify the effective configuration before any launch.
// AC_VM_CUSTOM_VIRTIO_API may be defined only with an SDK that declares the
// macOS 27 custom virtio API. Without it, macOS 27+ fails closed; a compiler
// version alone does not establish which SDK is in use.
@available(macOS 13.0, *)
enum IsolatedLinuxVMConfiguration {
    static let minimumMemory: UInt64 = 512 * 1024 * 1024
    static let maximumMemory: UInt64 = 4 * 1024 * 1024 * 1024
    static let memoryAlignment: UInt64 = 1024 * 1024
    static let maximumCPUCount = 4

    enum ConfigurationError: Error {
        case invalidBootLocation
        case invalidResourceLimits
        case unsupportedDeviceInspection
    }

    static func make(kernel: URL, initialRamdisk: URL, cpuCount: Int, memorySize: UInt64) throws -> VZVirtualMachineConfiguration {
        guard localAbsoluteFileURL(kernel), localAbsoluteFileURL(initialRamdisk), kernel != initialRamdisk else {
            throw ConfigurationError.invalidBootLocation
        }
        guard (1...maximumCPUCount).contains(cpuCount),
              (minimumMemory...maximumMemory).contains(memorySize),
              memorySize % memoryAlignment == 0 else {
            throw ConfigurationError.invalidResourceLimits
        }
        #if !AC_VM_CUSTOM_VIRTIO_API
        if #available(macOS 27.0, *) {
            throw ConfigurationError.unsupportedDeviceInspection
        }
        #endif

        let boot = VZLinuxBootLoader(kernelURL: kernel)
        boot.initialRamdiskURL = initialRamdisk
        boot.commandLine = ""

        let configuration = VZVirtualMachineConfiguration()
        configuration.platform = VZGenericPlatformConfiguration()
        configuration.bootLoader = boot
        configuration.cpuCount = cpuCount
        configuration.memorySize = memorySize
        configuration.socketDevices = [VZVirtioSocketDeviceConfiguration()]
        configuration.storageDevices = []
        configuration.networkDevices = []
        configuration.directorySharingDevices = []
        configuration.serialPorts = []
        configuration.consoleDevices = []
        configuration.entropyDevices = []
        configuration.memoryBalloonDevices = []
        configuration.audioDevices = []
        configuration.graphicsDevices = []
        configuration.keyboards = []
        configuration.pointingDevices = []
        if #available(macOS 15.0, *) {
            configuration.usbControllers = []
        }
        #if AC_VM_CUSTOM_VIRTIO_API
        if #available(macOS 27.0, *) {
            configuration.customVirtioDevices = []
        }
        #endif
        return configuration
    }

    // This is only a syntactic check, not a filesystem or identity check.
    private static func localAbsoluteFileURL(_ value: URL) -> Bool {
        value.isFileURL && (value.host == nil || value.host == "") &&
            value.path.hasPrefix("/") && !value.path.contains("\0") &&
            value.query == nil && value.fragment == nil
    }
}
