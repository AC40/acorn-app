import AcornSpeech
import Foundation
import Testing
@testable import AcornVoice

@MainActor
private final class FakeSystem: PhoneCallSystem {
    var onEvent: ((PhoneCallEvent) -> Void)?
    var log: [String] = []
    var refuses = false
    /// Runs while the system is being asked.
    var meanwhile: (() -> Void)?

    func start(_ id: UUID, name: String) async throws {
        log.append("start \(name)")
        meanwhile?()
        if refuses { throw CocoaError(.featureUnsupported) }
    }
    func connected(_ id: UUID) { log.append("connected") }
    func end(_ id: UUID) { log.append("end") }
    func failed(_ id: UUID) { log.append("failed") }
    /// Like CallKit: what the app asks for comes back as an event.
    func mute(_ id: UUID, _ on: Bool) { log.append("mute \(on)"); onEvent?(.muted(on)) }
    func hold(_ id: UUID, _ on: Bool) { log.append("hold \(on)"); onEvent?(.held(on)) }
}

@MainActor
private final class FakeSound: PhoneCallSound {
    var log: [String] = []
    var breaks = false
    func leaveToSystem() throws { log.append("system") }
    func takeBack() { log.append("own") }
    func turnOn() throws { if breaks { throw CocoaError(.featureUnsupported) }; log.append("on") }
    func turnOff() { log.append("off") }
}

@MainActor
@Suite("Calls as phone calls")
struct PhoneCallTests {
    private let system = FakeSystem()
    private let sound = FakeSound()

    private final class Heard { var log: [String] = [] }
    private let heard = Heard()

    private func call(patience: @escaping @MainActor () async -> Void = { try? await Task.sleep(for: .seconds(60)) }) -> PhoneCall { PhoneCall(system: system, sound: sound, patience: patience) }

    private func start(_ c: PhoneCall, isMuted: Bool = false) async -> Bool {
        await c.start(name: "Nova", isMuted: isMuted) { [heard] change in
            let words = switch change {
            case .muted(let on): "muted \(on)"
            case .held(let on): "held \(on)"
            case .soundOn: "sound"
            case .soundFailed: "no sound"
            case .ended: "ended"
            case .left: "left"
            }
            heard.log.append(words)
        }
    }

    @Test func aCallFromStartToEnd() async {
        let c = call()
        #expect(await start(c))
        #expect(c.phase == .connecting)
        system.onEvent?(.soundOn)
        c.connected()
        c.connected()
        #expect(c.phase == .talking)
        c.end()
        #expect(c.phase == .none)
        #expect(system.log == ["start Nova", "connected", "end"])
        #expect(sound.log == ["system", "on", "off"])
        #expect(heard.log == ["sound"])
        // The system answers late: no sound for a call that is over.
        system.onEvent?(.soundOn)
        system.onEvent?(.ended)
        #expect(sound.log == ["system", "on", "off"] && heard.log == ["sound"])
    }

    @Test func aRefusedCallStaysInTheApp() async {
        system.refuses = true
        let c = call()
        #expect(await start(c) == false)
        #expect(!c.isActive && sound.log == ["system", "own"])
        // The next one can be a phone call again.
        system.refuses = false
        #expect(await start(c))
    }

    @Test func onlyOneCallAtATime() async {
        let c = call()
        #expect(await start(c))
        #expect(await start(c) == false)
        c.skip()
        // The second one takes neither the call nor the sound of the first.
        #expect(c.isActive && sound.log == ["system"])
    }

    @Test func endedWhileTheSystemIsAsked() async {
        let c = call()
        system.meanwhile = { c.end() }
        #expect(await start(c))
        #expect(!c.isActive)
        #expect(system.log.last == "end")
    }

    @Test func muteGoesBothWaysAndNotInCircles() async {
        let c = call()
        #expect(await start(c, isMuted: true))
        #expect(system.log == ["start Nova", "mute true"])
        c.setMuted(true)
        #expect(system.log.count == 2)
        system.onEvent?(.muted(false))
        // The app takes it over and says it back.
        c.setMuted(false)
        #expect(system.log.count == 2)
        #expect(heard.log == ["muted true", "muted false"])
    }

    @Test func aPhoneCallHoldsItAndItGoesOn() async {
        let c = call()
        #expect(await start(c))
        system.onEvent?(.soundOn)
        c.connected()
        system.onEvent?(.held(true))
        system.onEvent?(.soundOff)
        #expect(c.phase == .held)
        system.onEvent?(.othersEnded)
        system.onEvent?(.held(false))
        system.onEvent?(.soundOn)
        #expect(c.phase == .talking)
        #expect(system.log.filter { $0.hasPrefix("hold") } == ["hold false"])
        #expect(sound.log == ["system", "on", "off", "on"])
        #expect(heard.log == ["sound", "held true", "held false", "sound"])
    }

    @Test func heldBeforeTheBotIsThere() async {
        let c = call()
        #expect(await start(c))
        system.onEvent?(.held(true))
        c.connected()
        #expect(c.phase == .held)
        c.resume()
        #expect(c.phase == .talking)
    }

    @Test func endedOutsideTheApp() async {
        let c = call()
        #expect(await start(c))
        system.onEvent?(.ended)
        #expect(!c.isActive && heard.log == ["ended"] && sound.log.last == "off")
        c.end()
        #expect(!system.log.contains("end"))
    }

    @Test func faultsAreNamed() async {
        let c = call()
        sound.breaks = true
        #expect(await start(c))
        system.onEvent?(.soundOn)
        #expect(heard.log == ["no sound"])
        c.end(failed: true)
        #expect(system.log.last == "failed")
    }

    @Test func withoutSoundTheAppGoesOnAlone() async {
        let c = call(patience: {})
        #expect(await start(c))
        c.connected()
        await c.waiting?.value
        #expect(!c.isActive && heard.log == ["left"] && system.log.last == "failed" && sound.log.last == "own")
    }

    @Test func withSoundItStaysAPhoneCall() async {
        let c = call(patience: {})
        #expect(await start(c))
        c.connected()
        system.onEvent?(.soundOn)
        await c.waiting?.value
        #expect(c.phase == .talking && heard.log == ["sound"])
    }

    @Test func theSessionFollowsThePhone() {
        let devices = AudioDevices(hardware: StandInHardware(SpeechStandIn()), defaults: UserDefaults(suiteName: "acorn-voice-\(UUID())")!)
        let s = VoiceSession(connection: VoiceConnection(join: { throw CancellationError() }, transcribe: { _ in "" }), devices: devices)
        s.call.state = .listening
        s.phoneChanged(.muted(true))
        #expect(s.isMuted)
        s.phoneChanged(.held(true))
        #expect(s.isOnHold)
        s.phoneChanged(.held(false))
        #expect(!s.isOnHold && s.isActive)
        s.phoneChanged(.ended)
        #expect(!s.isActive && s.endedOutside && s.error == nil)
    }
}
