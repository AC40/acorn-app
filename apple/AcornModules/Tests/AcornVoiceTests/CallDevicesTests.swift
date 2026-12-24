import AcornSpeech
import LiveKit
import Testing
@testable import AcornVoice

@MainActor
struct CallDevicesTests {
    @Test func devicesAreFoundByIdThenByName() {
        let list = [(id: "1", name: "MacBook Pro Microphone"), (id: "2", name: "USB"), (id: "3", name: "USB"), (id: "4", name: "Headset")]
        #expect(CallDevices.match(nil, in: list) == nil)
        #expect(CallDevices.match(.init(id: "3", name: "USB"), in: list) == "3")
        #expect(CallDevices.match(.init(id: "9", name: "Headset"), in: list) == "4")
        // Two of the same name: not a guess.
        #expect(CallDevices.match(.init(id: "9", name: "USB"), in: list) == nil)
        #expect(CallDevices.match(.init(id: "9", name: "Gone"), in: list) == nil)
    }

    #if os(macOS)
    /// Reading the lists opens nothing. The ids of Acorn's menu must be those
    /// of LiveKit, or a choice would do nothing in a call. A Mac can also have
    /// joined speakers that LiveKit leaves out; the call says that then.
    @Test func liveKitKnowsTheDevicesInUse() {
        let hardware = SystemAudioHardware()
        let inputs = AudioManager.shared.inputDevices.map { (id: $0.deviceId, name: $0.name) }
        let outputs = AudioManager.shared.outputDevices.map { (id: $0.deviceId, name: $0.name) }
        if let d = hardware.current(.input) { #expect(CallDevices.match(d, in: inputs) == d.id, "\(d.name) is not in \(inputs)") }
        if let d = hardware.current(.output) { #expect(CallDevices.match(d, in: outputs) == d.id, "\(d.name) is not in \(outputs)") }
    }

    @Test func aDeviceThatCallsCannotUseIsNamed() {
        #expect(CallDevices.unusable("Desk and Kitchen", instead: "MacBook Pro Speakers") == "Desk and Kitchen does not work in calls. Using MacBook Pro Speakers.")
    }
    #endif
}
