// Minimal Apple Silicon lab VM. No network device or shared directories.
import Foundation
import Virtualization

func file(_ name: String) -> URL {
    URL(fileURLWithPath: FileManager.default.currentDirectoryPath).appendingPathComponent(name)
}
let args = CommandLine.arguments
guard args.count == 4, args[1].range(of: "^[a-z-]+$", options: .regularExpression) != nil,
      let memory = UInt64(args[2]), (1...4).contains(memory),
      let seconds = Int(args[3]), (0...86400).contains(seconds) else {
    fatalError("Expected lab mode, RAM in GiB and test duration")
}
let conf = VZVirtualMachineConfiguration()
let linux = VZLinuxBootLoader(kernelURL: file("vmlinuz"))
linux.initialRamdiskURL = file("initrd")
linux.commandLine = "console=hvc0 root=/dev/vda rw rootwait labmode=\(args[1]) labseconds=\(seconds) panic=0 systemd.show_status=no"
conf.bootLoader = linux
conf.cpuCount = 3
conf.memorySize = memory << 30
conf.entropyDevices = [VZVirtioEntropyDeviceConfiguration()]
let serial = VZVirtioConsoleDeviceSerialPortConfiguration()
serial.attachment = VZFileHandleSerialPortAttachment(fileHandleForReading: nil, fileHandleForWriting: .standardOutput)
conf.serialPorts = [serial]
conf.storageDevices = try ["guest.img", "bundle.tar", "recovery.img"].map { name in
    let disk = try VZDiskImageStorageDeviceAttachment(url: file(name), readOnly: name == "bundle.tar")
    return VZVirtioBlockDeviceConfiguration(attachment: disk)
}
try conf.validate()

class Monitor: NSObject, VZVirtualMachineDelegate {
    func guestDidStop(_ vm: VZVirtualMachine) { exit(0) }
    func virtualMachine(_ vm: VZVirtualMachine, didStopWithError error: Error) {
        print(error)
        exit(1)
    }
}
let monitor = Monitor()
let vm = VZVirtualMachine(configuration: conf)
vm.delegate = monitor
vm.start { result in
    if case let .failure(error) = result { print(error); exit(1) }
}
DispatchQueue.main.asyncAfter(deadline: .now() + .seconds(seconds + 1200)) {
    print("Guest timed out")
    exit(1)
}
dispatchMain()
