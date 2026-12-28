import AcornSpeech
import LiveKit
import Testing
@testable import AcornVoice

@MainActor
struct CallDevicesTests {
    #if os(macOS)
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
