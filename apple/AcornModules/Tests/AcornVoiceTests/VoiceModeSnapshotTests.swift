#if os(macOS) // Snapshots render with AppKit.
import AcornBlob
import AcornTangram
import AcornSpeech
import AppKit
import Foundation
import SwiftUI
import Testing
@testable import AcornVoice

@MainActor
enum Snapshot {
    static var directory: URL {
        let path = ProcessInfo.processInfo.environment["ACORN_RENDER_DIR"] ?? "/tmp/acorn-renders"
        let url = URL(fileURLWithPath: path)
        try? FileManager.default.createDirectory(at: url, withIntermediateDirectories: true)
        return url
    }

    @discardableResult
    static func render<V: View>(_ view: V, size: CGSize, name: String, scale: CGFloat = 2) throws -> URL {
        let renderer = ImageRenderer(content: view.frame(width: size.width, height: size.height))
        renderer.scale = scale
        renderer.isOpaque = false
        guard let image = renderer.cgImage else { throw CocoaError(.fileWriteUnknown) }
        let url = directory.appendingPathComponent("\(name).png")
        let rep = NSBitmapImageRep(cgImage: image)
        guard let data = rep.representation(using: .png, properties: [:]) else { throw CocoaError(.fileWriteUnknown) }
        try data.write(to: url)
        return url
    }
}

@Suite("Voice mode rendering")
@MainActor
struct VoiceModeSnapshotTests {
    let colors = Color.palette(["#7C5CFF", "#FF6FB5", "#FFB347"])
    let teal = Color.palette(["#16C2A3", "#3B82F6", "#A3E635"])
    let phone = CGSize(width: 393, height: 852)
    let mac = CGSize(width: 920, height: 720)

    @Test func rendersAllStates() throws {
        let turns = [VoiceTurn(role: .user, text: "What's on my calendar this afternoon?")]
        let cases: [(String, VoiceSession, CGSize, [Color], Int)] = [
            ("voice-listening-phone", .preview(state: .listening, partialTranscript: "What's on my calendar this after", inputLevel: 0.55), phone, colors, 7),
            ("voice-thinking-phone", .preview(state: .thinking, turns: turns), phone, colors, 7),
            ("voice-speaking-phone", .preview(state: .speaking,
                                              replyText: "You have two things this afternoon. A design review at 2 PM with Mia, and your dentist at 4:30.",
                                              turns: turns, outputLevel: 0.7), phone, colors, 7),
            ("voice-ptt-phone", .preview(state: .listening, inputLevel: 0.2, inputMode: .pushToTalk), phone, teal, 42),
            ("voice-name-phone", .preview(state: .listening, inputMode: .nameOnly), phone, colors, 7),
            ("voice-name-each-phone", .preview(state: .listening, inputMode: .nameOnly, nameEachTime: true), phone, colors, 7),
            ("voice-name-talks-phone", .preview(state: .listening, inputMode: .nameOnly, inConversation: true), phone, colors, 7),
            ("voice-name-overhears-mac", .preview(state: .listening, partialTranscript: "And then the printer was gone, so we took the old one", inputLevel: 0.4, inputMode: .nameOnly), mac, teal, 42),
            ("voice-muted-phone", .preview(state: .listening, isMuted: true), phone, teal, 42),
            ("voice-error-phone", .preview(state: .idle, error: .microphoneDenied), phone, colors, 7),
            ("voice-server-error-mac", .preview(state: .idle, error: .server(message: "Voice mode needs an ElevenLabs key.", hint: "Add it in Settings › Voice.")), mac, teal, 42),
            ("voice-preparing-mac", .preview(state: .preparing, statusDetail: "Connecting to the voice server…"), mac, colors, 7),
            ("voice-speaking-mac", .preview(state: .speaking,
                                            replyText: "Sure. I moved the meeting to Thursday at ten and told Mia.",
                                            turns: [VoiceTurn(role: .user, text: "Move my design review to Thursday morning.")],
                                            outputLevel: 0.45), mac, teal, 42),
        ]
        for (name, session, size, palette, seed) in cases {
            let url = try Snapshot.render(VoiceModeView.snapshot(session: session, botName: "Nova", colors: palette, seed: seed),
                                          size: size, name: name)
            print("[render] \(url.path)")
        }
    }

    /// Hardware whose headset can go away.
    private final class Hardware: AudioHardware {
        var list = [AudioDevice(id: "a", name: "MacBook Pro Microphone"), AudioDevice(id: "b", name: "Headset with a Long Name")]
        var onChange: (() -> Void)?
        func devices(_ direction: AudioDirection) -> [AudioDevice] { list }
        func current(_ direction: AudioDirection) -> AudioDevice? { list.first }
    }

    @Test func saysThatTheHeadsetIsGone() throws {
        let hardware = Hardware()
        let devices = AudioDevices(hardware: hardware, defaults: UserDefaults(suiteName: "acorn-voice-\(UUID())")!)
        devices.choose(hardware.list[1], .input)
        hardware.list.removeLast()
        hardware.onChange?()
        #expect(devices.notice == "Headset with a Long Name is gone. Using MacBook Pro Microphone.")
        for (name, size) in [("voice-device-gone-phone", phone), ("voice-device-gone-small-mac", CGSize(width: 640, height: 480))] {
            let session = VoiceSession(connection: .offline, devices: devices)
            session.applyPreview(state: .speaking, partialTranscript: "", replyText: "You have two things this afternoon. A design review at 2 PM with Mia, and your dentist at 4:30.",
                                 turns: [VoiceTurn(role: .user, text: "What's on my calendar this afternoon?")],
                                 inputLevel: 0, outputLevel: 0.7, isMuted: false, isTalking: false, error: nil, statusDetail: nil)
            try Snapshot.render(VoiceModeView.snapshot(session: session, botName: "Nova", colors: colors, seed: 7), size: size, name: name)
        }
    }

    @Test func rendersSeveralBots() throws {
        let palettes: [([String], Int)] = [
            (["#7C5CFF", "#FF6FB5", "#FFB347"], 7),
            (["#16C2A3", "#3B82F6", "#A3E635"], 42),
            (["#F43F5E", "#F59E0B", "#FDE68A"], 1234),
            (["#0EA5E9", "#6366F1", "#22D3EE"], 99),
        ]
        let grid = HStack(spacing: 0) {
            ForEach(Array(palettes.enumerated()), id: \.offset) { i, p in
                VStack(spacing: 0) {
                    TangramView(look: TangramLook(shape: nil, colors: Color.palette(p.0), seed: p.1), motion: .still)
                    TangramView(look: TangramLook(shape: nil, colors: Color.palette(p.0), seed: p.1), state: .speaking, level: 0.9, motion: .still)
                }
                .frame(width: 220, height: 440)
                .id(i)
            }
        }
        .background(Color(red: 0.035, green: 0.035, blue: 0.05))
        try Snapshot.render(grid, size: CGSize(width: 880, height: 440), name: "avatar-grid")
    }
}
#endif
