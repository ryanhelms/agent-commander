import Foundation
import Virtualization

@main
enum VMConfigurationTests {
    static func require(_ condition: @autoclosure () -> Bool, _ message: String) throws {
        if !condition() { throw Failure(message: message) }
    }

    struct Failure: Error { let message: String }

    static func main() throws {
        let kernel = URL(fileURLWithPath: "/synthetic/kernel")
        let ramdisk = URL(fileURLWithPath: "/synthetic/initramfs")
        #if !AC_VM_CUSTOM_VIRTIO_API
        if #available(macOS 27.0, *) {
            do {
                _ = try IsolatedLinuxVMConfiguration.make(kernel: kernel, initialRamdisk: ramdisk, cpuCount: 2, memorySize: 1024 * 1024 * 1024)
            } catch IsolatedLinuxVMConfiguration.ConfigurationError.unsupportedDeviceInspection {
                print("Unsupported device inspection failed closed; no VM was started")
                return
            }
            throw Failure(message: "unsupported runtime accepted")
        }
        #endif
        let vm = try IsolatedLinuxVMConfiguration.make(kernel: kernel, initialRamdisk: ramdisk, cpuCount: 2, memorySize: 1024 * 1024 * 1024)
        guard let boot = vm.bootLoader as? VZLinuxBootLoader else { throw Failure(message: "wrong boot loader") }
        try require(boot.kernelURL == kernel && boot.initialRamdiskURL == ramdisk && boot.commandLine.isEmpty, "boot settings")
        try require(vm.platform is VZGenericPlatformConfiguration, "platform")
        try require(vm.cpuCount == 2 && vm.memorySize == 1024 * 1024 * 1024, "limits")
        try require(vm.socketDevices.count == 1 && vm.socketDevices[0] is VZVirtioSocketDeviceConfiguration, "socket")
        try require(vm.storageDevices.isEmpty && vm.networkDevices.isEmpty && vm.directorySharingDevices.isEmpty, "storage, network or sharing")
        try require(vm.serialPorts.isEmpty && vm.consoleDevices.isEmpty && vm.entropyDevices.isEmpty && vm.memoryBalloonDevices.isEmpty, "console or other devices")
        try require(vm.audioDevices.isEmpty && vm.graphicsDevices.isEmpty && vm.keyboards.isEmpty && vm.pointingDevices.isEmpty, "interactive devices")
        if #available(macOS 15.0, *) { try require(vm.usbControllers.isEmpty, "USB devices") }
        #if AC_VM_CUSTOM_VIRTIO_API
        if #available(macOS 27.0, *) { try require(vm.customVirtioDevices.isEmpty, "custom virtio devices") }
        #endif
        let lower = try IsolatedLinuxVMConfiguration.make(kernel: kernel, initialRamdisk: ramdisk, cpuCount: 1, memorySize: IsolatedLinuxVMConfiguration.minimumMemory)
        let upper = try IsolatedLinuxVMConfiguration.make(kernel: kernel, initialRamdisk: ramdisk, cpuCount: IsolatedLinuxVMConfiguration.maximumCPUCount, memorySize: IsolatedLinuxVMConfiguration.maximumMemory)
        try require(lower.cpuCount == 1 && lower.memorySize == IsolatedLinuxVMConfiguration.minimumMemory, "lower limits")
        try require(upper.cpuCount == IsolatedLinuxVMConfiguration.maximumCPUCount && upper.memorySize == IsolatedLinuxVMConfiguration.maximumMemory, "upper limits")

        func mustReject(_ kernel: URL, _ ramdisk: URL, _ cpus: Int, _ memory: UInt64) throws {
            do {
                _ = try IsolatedLinuxVMConfiguration.make(kernel: kernel, initialRamdisk: ramdisk, cpuCount: cpus, memorySize: memory)
            } catch is IsolatedLinuxVMConfiguration.ConfigurationError {
                return
            }
            throw Failure(message: "invalid configuration accepted")
        }
        let memory: UInt64 = 1024 * 1024 * 1024
        try mustReject(URL(string: "https://example.invalid/kernel")!, ramdisk, 2, memory)
        try mustReject(URL(string: "file://remote.invalid/kernel")!, ramdisk, 2, memory)
        try mustReject(URL(string: "file:///synthetic/kernel?query=1")!, ramdisk, 2, memory)
        try mustReject(URL(string: "file:///synthetic/kernel#fragment")!, ramdisk, 2, memory)
        try mustReject(kernel, kernel, 2, memory)
        try mustReject(kernel, ramdisk, 0, memory)
        try mustReject(kernel, ramdisk, 5, memory)
        try mustReject(kernel, ramdisk, 2, IsolatedLinuxVMConfiguration.minimumMemory - 1)
        try mustReject(kernel, ramdisk, 2, IsolatedLinuxVMConfiguration.maximumMemory + 1)
        try mustReject(kernel, ramdisk, 2, memory + 1)
        print("VM configuration checks passed; no VM was started")
    }
}
