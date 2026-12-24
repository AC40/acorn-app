import Foundation
import Testing
@testable import AcornSpeech
@preconcurrency import AVFoundation

struct SpeechTextTests {
    @Test func markdownBecomesSentences() {
        let text = """
        # Plan for *today*

        Here is **the plan**: see [the page](https://a.b/c) or https://www.example.com/x?y=1.
        - [ ] Buy `milk` 🥛
        - Call snake_case_name
        ```swift
        let secret = 1
        ```
        | a | b |
        |---|---|
        | 1 | 2 |

        ---
        > Done!
        """
        #expect(SpeechText.plain(text) == """
        Plan for today.
        Here is the plan: see the page or example.com. Buy milk. Call snake_case_name. There is code here, on your screen. There is a table here, on your screen.
        Done!
        """)
        #expect(SpeechText.plain("```\nx") == "There is code here, on your screen.")
        #expect(SpeechText.plain("👍") == "")
        #expect(SpeechText.plain("2 * 3 * 4 = 24") == "2 * 3 * 4 = 24.")
    }

    @Test func piecesAreWholeSentences() {
        let text = (1...40).map { "This is sentence number \($0)." }.joined(separator: " ")
        let p = SpeechText.pieces(text)
        #expect(p.count > 1 && p[0].count <= 160 && p.allSatisfy { $0.count <= 600 && $0.hasSuffix(".") })
        #expect(p.joined(separator: " ") == text)
        let long = String(repeating: "word ", count: 400)
        #expect(SpeechText.pieces(long).allSatisfy { $0.count <= 600 })
        #expect(SpeechText.pieces("").isEmpty)
    }

    /// The same cases as in server/internal/voice/answer_test.go.
    @Test func termsAreTheSameAsOnTheServer() {
        let terms = [SpokenTerm(term: "Kees", say: "Case", heard: ["kase", "case Jansen"]), SpokenTerm(term: "Nguyen", say: "Win"),
                     SpokenTerm(term: "C++", say: "see plus plus"), SpokenTerm(term: "Case", say: "Kees")]
        for (text, want) in ["Kees and nguyen met.": "Case and Win met.", "Keeshond, KEES's": "Keeshond, Case's", "I like C++.": "I like see plus plus.",
                             "Kees_x stays": "Kees_x stays", "": "", "Grüße an Nguyen, ünguyen": "Grüße an Win, ünguyen"] {
            #expect(SpeechText.pronounce(text, terms) == want)
        }
        #expect(SpeechText.correct("Call Kase and case jansen in this case.", terms) == "Call Kees and Kees in this case.")
    }

    @Test func voiceFitsTheLanguage() {
        let voices = [SystemVoice(id: "a", name: "Anna", language: "de-DE", quality: 1), SystemVoice(id: "p", name: "Petra", language: "de-DE", quality: 3),
                      SystemVoice(id: "s", name: "Samantha", language: "en-US", quality: 1), SystemVoice(id: "d", name: "Daniel", language: "en-GB", quality: 1)]
        #expect(SystemVoice.choose(from: voices, language: "de", device: "en-US", wanted: nil)?.id == "p")
        #expect(SystemVoice.choose(from: voices, language: "de", device: "en-US", wanted: voices[3])?.id == "p")
        #expect(SystemVoice.choose(from: voices, language: "en", device: "de-DE", wanted: voices[3])?.id == "d")
        #expect(SystemVoice.choose(from: voices, language: nil, device: "de-DE", wanted: voices[3])?.id == "d")
        #expect(SystemVoice.choose(from: voices, language: "en", device: "en-GB", wanted: nil)?.id == "d")
        #expect(SystemVoice.choose(from: voices, language: "ja", device: "en-GB", wanted: nil)?.id != nil)
    }
}

@MainActor
struct AudioDevicesTests {
    let mac = AudioDevice(id: "mac", name: "Mac Microphone"), pods = AudioDevice(id: "pods", name: "AirPods")
    let speaker = AudioDevice(id: "spk", name: "Mac Speakers"), podsOut = AudioDevice(id: "pods", name: "AirPods")

    func make() -> (AudioDevices, StandInHardware, UserDefaults) {
        var s = SpeechStandIn()
        s.inputs = [mac, pods]
        s.outputs = [speaker, podsOut]
        s.systemInput = "mac"
        s.systemOutput = "spk"
        let hw = StandInHardware(s)
        let d = UserDefaults(suiteName: "acorn.test.\(UUID().uuidString)")!
        return (AudioDevices(hardware: hw, defaults: d), hw, d)
    }

    @Test func choiceIsSavedAndSurvivesItsDevice() {
        let (a, hw, d) = make()
        var calls = 0
        _ = a.listen { calls += 1 }
        #expect(a.usedName(.input) == "Mac Microphone")
        a.choose(pods, .input)
        a.choose(podsOut, .output)
        #expect(a.usedName(.input) == "AirPods" && calls == 2)
        // The headset is gone.
        hw.state.inputs = [mac]
        #expect(a.resolution(.input) == .init(device: nil, isMissing: true))
        #expect(a.usedName(.input) == "Mac Microphone")
        #expect(a.notice == "AirPods is gone. Using Mac Microphone.")
        #expect(a.inputChoice == pods && calls == 3)
        // Another start of the app knows the choice, too.
        #expect(AudioDevices(hardware: StandInHardware(SpeechStandIn()), defaults: d).inputChoice == pods)
        hw.state.inputs = [mac, pods]
        #expect(a.notice == "AirPods is back." && a.usedName(.input) == "AirPods" && calls == 4)
        a.choose(nil, .input)
        #expect(a.usedName(.input) == "Mac Microphone" && AudioDevices(hardware: StandInHardware(SpeechStandIn()), defaults: d).inputChoice == nil)
    }

    @Test func aDeviceWithANewIdIsFoundByItsName() {
        let usb = AudioDevice(id: "usb-1", name: "Desk Mic")
        #expect(AudioDevices.resolve(choice: usb, available: [mac, .init(id: "usb-2", name: "Desk Mic")]).device?.id == "usb-2")
        #expect(AudioDevices.resolve(choice: usb, available: [.init(id: "usb-2", name: "Desk Mic"), .init(id: "usb-3", name: "Desk Mic")]).isMissing)
    }

    @Test func readingStopsWhenTheHeadphonesGo() async throws {
        let (a, hw, d) = make()
        a.choose(podsOut, .output)
        let player = SilentPlayer(duration: 30)
        let r = SpeechReader(devices: a, defaults: d) { _ in player }
        r.read("Hello there.", item: "m", title: "Ada", voice: SpeechVoice(server: { _ in .init(data: Data([1]), name: "Lily") }))
        try await until { r.phase == .playing }
        #expect(player.device == "pods" && r.voiceName == "Lily · ElevenLabs" && r.note == nil)
        hw.state.outputs = [speaker]
        #expect(r.phase == .paused && player.device == nil)
        r.toggle()
        #expect(r.phase == .playing)
        r.stop()
    }
}

@MainActor
struct SpeechReaderTests {
    final class Log { var players: [SilentPlayer] = [] }
    struct Broke: LocalizedError { var errorDescription: String? { "The ElevenLabs account has no credits left." } }

    func reader(_ log: Log, seconds: Double = 0.05) -> SpeechReader {
        let d = UserDefaults(suiteName: "acorn.test.\(UUID().uuidString)")!
        return SpeechReader(devices: AudioDevices(hardware: StandInHardware(SpeechStandIn()), defaults: d), defaults: d) { _ in
            log.players.append(SilentPlayer(duration: seconds))
            return log.players.last!
        }
    }

    @Test func readsAllPiecesAndEnds() async throws {
        let log = Log(), r = reader(log)
        r.read((1...30).map { "This is sentence number \($0)." }.joined(separator: " "), item: "m", title: "Ada", voice: SpeechVoice(server: { _ in .init(data: Data([1]), name: nil) }))
        #expect(r.phase == .loading && r.item == "m")
        try await until { r.phase == .idle }
        #expect(log.players.count > 1 && r.item == nil && r.problem == nil)
    }

    @Test func pauseSpeedAndStop() async throws {
        let log = Log(), r = reader(log, seconds: 20)
        r.read("Hello.", item: "m", title: "Ada", voice: SpeechVoice(server: { _ in .init(data: Data([1]), name: nil) }))
        try await until { r.phase == .playing }
        r.nextSpeed()
        #expect(r.speed == 1.25 && log.players[0].rate == 1.25)
        r.toggle()
        #expect(r.phase == .paused)
        r.toggle()
        #expect(r.phase == .playing)
        r.speed = 2
        r.nextSpeed()
        #expect(r.speed == 0.75)
        r.stop()
        #expect(r.phase == .idle && r.item == nil)
    }

    @Test func withoutCreditsTheDeviceReads() async throws {
        let log = Log(), r = reader(log, seconds: 20)
        r.read("Hello there, how are you today?", item: "m", title: "Ada", voice: SpeechVoice(server: { _ in throw Broke() }))
        try await until { r.phase == .playing || r.problem != nil }
        #expect(r.problem == nil)
        #expect(r.note == "The ElevenLabs account has no credits left. This is the voice of your device.")
        #expect(!r.voiceName.contains("ElevenLabs") && r.voiceName.contains("this"))
        r.stop()
    }

    @Test func withoutAKeyTheDeviceReadsAndSaysNothing() async throws {
        let log = Log(), r = reader(log, seconds: 20)
        r.read("Hello there, how are you today?", item: "m", title: "Ada", voice: SpeechVoice(server: { _ in throw SpeechVoice.NoServerVoice() }))
        try await until { r.phase == .playing || r.problem != nil }
        #expect(r.problem == nil && r.note == nil && r.voiceName.contains("this"))
        r.stop()
        // A sample of a voice is that voice or nothing.
        r.read("Hello.", item: "sample:x", title: "", voice: SpeechVoice(server: { _ in throw Broke() }, isExact: true))
        try await until { r.phase == .idle }
        #expect(r.problem == .voiceFailed("The ElevenLabs account has no credits left."))
    }

    @Test func nothingToRead() {
        let r = reader(Log())
        r.read("🎉", item: "m", title: "Ada", voice: SpeechVoice())
        #expect(r.problem == .nothingToRead && r.item == nil)
    }
}

@MainActor
struct DictationTests {
    final class FakeInput: DictationInput {
        var starts = 0, restarts = 0, stops = 0, broken = false
        func start(_ onBuffer: @escaping @Sendable (AVAudioPCMBuffer) -> Void) throws { starts += 1 }
        func restart() throws { restarts += 1; if broken { throw SpeechProblem.noMicrophone } }
        func stop() { stops += 1 }
    }

    final class FakeRecognizer: Recognizer {
        var say: (@MainActor (String, Bool) -> Void)?
        var last: String?
        var error: SpeechProblem?
        func prepare(onStep: @escaping @MainActor (String) -> Void) async throws { if let error { throw error } }
        func start(onWords: @escaping @MainActor (String, Bool) -> Void) async throws { say = onWords }
        nonisolated func feed(_ buffer: AVAudioPCMBuffer) {}
        func finish() async throws { if let last { say?(last, true) } }
        func cancel() {}
    }

    @Test func wordsComeLiveAndBecomeFinal() async {
        let hw = StandInHardware(SpeechStandIn()), devices = AudioDevices(hardware: hw, defaults: UserDefaults(suiteName: "acorn.test.\(UUID().uuidString)")!)
        let d = Dictation(devices: devices), input = FakeInput(), rec = FakeRecognizer()
        var seen: [String] = [], ended = 0
        d.onText = { seen.append($0) }
        d.onEnd = { ended += 1 }
        await d.start(rec, input, [SpokenTerm(term: "Nguyen", heard: ["when"])]) {}
        #expect(d.phase == .listening && input.starts == 1)
        rec.say?("Call", false)
        rec.say?("Call when", false)
        rec.say?("Call when.", true)
        rec.say?("To", false)
        #expect(seen == ["Call", "Call Nguyen", "Call Nguyen.", "Call Nguyen. To"])
        // Another microphone while it runs.
        hw.state.inputs = [AudioDevice(id: "x", name: "X")]
        #expect(input.restarts == 1)
        rec.last = "Tomorrow."
        await d.stop()
        #expect(d.text == "Call Nguyen. Tomorrow." && d.phase == .idle && ended == 1 && input.stops == 1)
        rec.say?("late", true)
        #expect(d.text == "Call Nguyen. Tomorrow.")
    }

    @Test func aLostMicrophoneKeepsTheWords() async throws {
        let hw = StandInHardware(SpeechStandIn()), devices = AudioDevices(hardware: hw, defaults: UserDefaults(suiteName: "acorn.test.\(UUID().uuidString)")!)
        let d = Dictation(devices: devices), input = FakeInput(), rec = FakeRecognizer()
        await d.start(rec, input, []) {}
        rec.say?("Half a", false)
        rec.last = "Half a sentence"
        input.broken = true
        hw.state.inputs = [AudioDevice(id: "x", name: "X")]
        try await until { d.phase == .idle }
        #expect(d.problem == .noMicrophone && d.text == "Half a sentence")
    }

    @Test func problemsHaveWords() async {
        let d = Dictation(devices: AudioDevices(hardware: StandInHardware(SpeechStandIn()), defaults: UserDefaults(suiteName: "acorn.test.\(UUID().uuidString)")!))
        let rec = FakeRecognizer()
        await d.start(rec, FakeInput(), []) { throw SpeechProblem.microphoneDenied }
        #expect(d.phase == .idle && d.problem == .microphoneDenied && d.problem?.settingsURL != nil)
        rec.error = .languageMissing("Klingon")
        await d.start(rec, FakeInput(), []) {}
        #expect(d.problem == .languageMissing("Klingon") && d.problem?.settingsURL == nil)
    }

    @Test func joinKeepsPunctuation() {
        #expect(Dictation.join("Hello", ", you") == "Hello, you")
        #expect(Dictation.join("Hello.", "(yes)") == "Hello. (yes)")
        #expect(Dictation.join("", "Hi") == "Hi")
    }
}

@MainActor
func until(_ limit: Double = 30, _ cond: () -> Bool) async throws {
    let end = ContinuousClock.now + .seconds(limit)
    while !cond() {
        try #require(ContinuousClock.now < end)
        try await Task.sleep(for: .milliseconds(10))
    }
}
