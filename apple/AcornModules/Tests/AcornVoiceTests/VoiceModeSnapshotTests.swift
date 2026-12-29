#if os(macOS)
import AcornSpeech
import AcornTangram
import Pictures
import SwiftUI
import Testing
@testable import AcornVoice

@Suite("Voice mode rendering")
@MainActor
struct VoiceModeSnapshotTests {
    let phone = CGSize(width: 393, height: 852), mac = CGSize(width: 920, height: 720)
    let callWindow = CGSize(width: 380, height: 580), smallestCallWindow = CGSize(width: 340, height: 540)
    let question = VoiceTurn(role: .user, text: "What's on my calendar this afternoon?")
    let answer = TranscriptAssembler.Update(segment: "b", text: "You have two things this afternoon. A design review at 2 PM with Mia, and your dentist at 4:30.")

    private func session(_ state: VoiceSession.State, devices: AudioDevices? = nil, _ change: (VoiceSession) -> Void = { _ in }) -> VoiceSession {
        let s = VoiceSession(connection: VoiceConnection(join: { throw CancellationError() }, transcribe: { _ in "" }), devices: devices ?? self.devices())
        s.call.state = state
        change(s)
        return s
    }

    private func devices() -> AudioDevices {
        AudioDevices(hardware: StandInHardware(SpeechStandIn()), defaults: UserDefaults(suiteName: "acorn-voice-\(UUID())")!)
    }

    private func picture(_ session: VoiceSession, _ size: CGSize, _ name: String) throws -> Snapshot {
        let view = VoiceModeView(session: session, botName: "Nova", colors: TangramColor.standard.map(\.color), seed: 7, shape: nil,
                                 autoStart: false, frozenTime: 12.3, onEnd: {})
        return try Snapshot(of: view, size: size, name: "voice-\(name)-\(size == phone ? "phone" : size == mac ? "mac" : "window-\(Int(size.width))")")
    }

    @Test func everyStateLooksDifferent() throws {
        let cases: [(String, VoiceSession)] = [
            ("preparing", session(.preparing) { $0.call.statusDetail = "Connecting to the voice server…" }),
            ("listening", session(.listening)),
            ("hears", session(.listening) { $0.call.partialTranscript = "What's on my calendar this after" }),
            ("works-beside", session(.listening) { $0.call.statusDetail = "Reading the calendar" }),
            ("thinking", session(.thinking) { $0.call.turns = [question] }),
            ("thinking-tool", session(.thinking) { $0.call.turns = [question]; $0.call.statusDetail = "Reading the calendar" }),
            ("speaking", session(.speaking) { $0.call.turns = [question]; $0.call.reply = answer; $0.outputLevel = 0.7 }),
            ("muted", session(.listening) { $0.isMuted = true }),
            ("ptt", session(.listening) { $0.call.inputMode = .pushToTalk }),
            ("ptt-held", session(.listening) { $0.call.inputMode = .pushToTalk; $0.call.isTalking = true }),
            ("name", session(.listening) { $0.call.inputMode = .nameOnly }),
            ("name-each", session(.listening) { $0.call.inputMode = .nameOnly; $0.call.nameEachTime = true }),
            ("name-talks", session(.listening) { $0.call.inputMode = .nameOnly; $0.call.inConversation = true }),
            ("notice", session(.listening) { $0.call.notice = "ElevenLabs could not speak." }),
            ("memo-problem", session(.listening) { $0.memoProblem = "Voice memo: No words were heard in the voice memo." }),
            ("error", session(.idle) { $0.error = .microphoneDenied }),
            ("server-error", session(.idle) { $0.error = .server(message: "Voice mode needs an ElevenLabs key.", hint: "Add it in Settings › Voice.") }),
        ]
        for size in [phone, mac, callWindow, smallestCallWindow] {
            var seen: [(name: String, picture: Snapshot)] = []
            for (name, session) in cases {
                let now = try picture(session, size, name)
                #expect(try now.looksLike(picture(session, size, name)), "\(name) does not stand still")
                let same = seen.first { $0.picture.looksLike(now) }?.name
                #expect(same == nil, "\(name) looks like \(same ?? "")")
                seen.append((name, now))
            }
        }
    }

    @Test func aSmallWindowShowsTheWholeAnswer() throws {
        for size in [callWindow, smallestCallWindow] {
            func speaks(_ text: String) -> VoiceSession {
                session(.speaking) { $0.call.turns = [question]; $0.call.reply = .init(segment: "b", text: text) }
            }
            let shown = try picture(speaks(answer.text), size, "answer")
            let otherStart = try picture(speaks(answer.text.replacingOccurrences(of: "You have two", with: "You gave six")), size, "answer-other-start")
            #expect(!shown.looksLike(otherStart), "the start of the answer is cut off")
        }
    }

    @Test func rendersACallOnHold() throws {
        for size in [phone, CGSize(width: 375, height: 667)] {
            let held = session(.listening)
            held.phoneChanged(.held(true))
            #expect(held.isOnHold)
            #expect(try !picture(held, size, "hold").looksLike(picture(session(.listening), size, "no-hold")))
            held.phoneChanged(.held(false))
            #expect(!held.isOnHold)
        }
    }

    @Test func saysThatTheHeadsetIsGone() throws {
        var state = SpeechStandIn()
        state.inputs = [AudioDevice(id: "a", name: "MacBook Pro Microphone"), AudioDevice(id: "b", name: "Headset with a Long Name")]
        let hardware = StandInHardware(state)
        let devices = AudioDevices(hardware: hardware, defaults: UserDefaults(suiteName: "acorn-voice-\(UUID())")!)
        devices.choose(state.inputs?.last, .input)
        hardware.state.inputs?.removeLast()
        #expect(devices.notice == "Headset with a Long Name is gone. Using MacBook Pro Microphone.")
        for size in [phone, CGSize(width: 640, height: 480)] {
            let quiet = session(.speaking) { $0.call.turns = [question]; $0.call.reply = answer }
            let told = session(.speaking, devices: devices) { $0.call.turns = [question]; $0.call.reply = answer }
            #expect(try !picture(told, size, "device-gone").looksLike(picture(quiet, size, "device-there")))
        }
    }

    @Test func theHintSaysWhatSpaceDoes() {
        #expect(VoiceSession.InputMode.pushToTalk.keyHints == "Hold Space to talk · M to mute · Esc to end")
        #expect(VoiceSession.InputMode.handsFree.keyHints == "Space stops the answer · M to mute · Esc to end")
    }
}
#endif
