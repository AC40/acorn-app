import AcornSpeech
import LiveKit
import Testing
@testable import AcornVoice

@MainActor
struct CallDevicesTests {
    #if os(macOS)
    /// Reading the lists opens nothing. The ids of Acorn's menu must be those
    /// of LiveKit, or a choice would do nothing in a call. A Mac can also have
    /// joined speakers that LiveKit leaves out; the call says that then.
    @Test func liveKitKnowsTheDevicesInUse() {
        let mac = AudioDevices(), calls = AudioManager.shared
        if let d = mac.system(.input) { #expect(CallDevices.find(d, in: calls.inputDevices)?.deviceId == d.id, "\(d.name) is missing") }
        if let d = mac.system(.output) { #expect(CallDevices.find(d, in: calls.outputDevices)?.deviceId == d.id, "\(d.name) is missing") }
    }

    @Test func aDeviceThatCallsCannotUseIsNamed() {
        #expect(CallDevices.unusable("Desk and Kitchen", instead: "MacBook Pro Speakers") == "Desk and Kitchen does not work in calls. Using MacBook Pro Speakers.")
    }
    #endif
}
