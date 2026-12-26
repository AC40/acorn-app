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
        #expect(SpeechText.plain("```ls```\nThen wait.").hasSuffix("Then wait."))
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
        // A better voice wins over the country of the user.
        let premium = voices + [SystemVoice(id: "z", name: "Zoe", language: "en-US", quality: 3)]
        #expect(SystemVoice.choose(from: premium, language: "en", device: "en-GB", wanted: nil)?.id == "z")
        #expect(SystemVoice.choose(from: voices, language: "ja", device: "en-GB", wanted: nil)?.id != nil)
    }
}

struct VoiceFileTests {
    /// What a bot said must not stay behind as a sound file.
    @Test(.timeLimit(.minutes(1))) func aStoppedVoiceLeavesNoFile() async throws {
        let folder = FileManager.default.temporaryDirectory.appending(path: "acorn-voice-\(UUID().uuidString)")
        try FileManager.default.createDirectory(at: folder, withIntermediateDirectories: true)
        defer { try? FileManager.default.removeItem(at: folder) }
        func files() -> [String] { (try? FileManager.default.contentsOfDirectory(atPath: folder.path)) ?? [] }
        let text = String(repeating: "This is a long text that takes the voice a while. ", count: 400)
        let making = Task { try await VoiceFile.make(text, voice: nil, in: folder) }
        while files().isEmpty { try await Task.sleep(for: .milliseconds(5)) }
        making.cancel()
        await #expect(throws: CancellationError.self) { try await making.value }
        // The voice of the system may still deliver what it had begun.
        for _ in 0..<20 {
            #expect(files().isEmpty)
            try await Task.sleep(for: .milliseconds(25))
        }
    }

    @Test func aTaskThatIsCancelledAlreadyMakesNothing() async {
        let making = Task { withUnsafeCurrentTask { $0?.cancel() }; return try await VoiceFile.make("Hello.", voice: nil) }
        await #expect(throws: CancellationError.self) { try await making.value }
    }
}

struct MeterTests {
    private func sine(_ format: AVAudioCommonFormat) -> AVAudioPCMBuffer {
        let b = AVAudioPCMBuffer(pcmFormat: AVAudioFormat(commonFormat: format, sampleRate: 48000, channels: 1, interleaved: false)!, frameCapacity: 4800)!
        b.frameLength = 4800
        for i in 0..<4800 {
            let v = 0.1 * sin(Float(i) / 10)
            if let f = b.floatChannelData { f[0][i] = v } else { b.int16ChannelData![0][i] = Int16(v * 32767) }
        }
        return b
    }

    /// The microphone gives floats, a call gives whole numbers.
    @Test func bothKindsOfSoundAreAsLoud() {
        let a = Meter(), b = Meter(), quiet = Meter(curve: 1.4)
        a.hear(sine(.pcmFormatFloat32))
        b.hear(sine(.pcmFormatInt16))
        quiet.hear(sine(.pcmFormatInt16))
        let level = a.read()
        #expect(level > 0.5 && level < 1 && abs(level - b.read()) < 0.01)
        #expect(quiet.read() < level)
        // Without sound it sinks.
        #expect(a.read() < level)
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
        let d = scratchDefaults()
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
        #expect(a.resolution(.input) == .missing)
        #expect(a.usedName(.input) == "Mac Microphone")
        #expect(a.notice == "AirPods is gone. Using Mac Microphone.")
        #expect(a.choice(.input) == pods && calls == 3)
        // Another start of the app knows the choice, too.
        #expect(AudioDevices(hardware: StandInHardware(SpeechStandIn()), defaults: d).choice(.input) == pods)
        hw.state.inputs = [mac, pods]
        #expect(a.notice == "AirPods is back." && a.usedName(.input) == "AirPods" && calls == 4)
        a.choose(nil, .input)
        #expect(a.usedName(.input) == "Mac Microphone" && AudioDevices(hardware: StandInHardware(SpeechStandIn()), defaults: d).choice(.input) == nil)
    }

    @Test func aDeviceWithANewIdIsFoundByItsName() {
        let usb = AudioDevice(id: "usb-1", name: "Desk Mic")
        #expect(AudioDevices.resolve(choice: usb, available: [mac, .init(id: "usb-2", name: "Desk Mic")]).device?.id == "usb-2")
        #expect(AudioDevices.resolve(choice: usb, available: [.init(id: "usb-2", name: "Desk Mic"), .init(id: "usb-3", name: "Desk Mic")]) == .missing)
    }

    @Test func readingStopsWhenTheHeadphonesGo() async throws {
        let (a, hw, d) = make()
        a.choose(podsOut, .output)
        let player = SilentPlayer(duration: 30)
        let r = SpeechReader(devices: a, defaults: d) { _ in player }
        r.read("Hello there.", item: "m", title: "Ada", voice: SpeechVoice(server: { _ in .init(data: Data([1]), name: "Lily", maker: "ElevenLabs") }))
        try await until { r.phase == .playing }
        #expect(player.device == "pods" && r.voiceName == "Lily · ElevenLabs" && r.note == nil)
        hw.state.outputs = [speaker]
        #expect(r.phase == .paused && player.device == nil)
        r.toggle()
        #expect(r.phase == .playing)
        r.stop()
    }

    /// The first sound takes seconds: the headset can go in the meantime.
    @Test func headphonesThatGoWhileItLoadsKeepItSilent() async throws {
        let (a, hw, d) = make()
        a.choose(podsOut, .output)
        let player = SilentPlayer(duration: 30), loaded = AsyncStream<Void>.makeStream()
        let r = SpeechReader(devices: a, defaults: d) { _ in player }
        r.read("Hello there.", item: "m", title: "Ada", voice: SpeechVoice(server: { _ in
            for await _ in loaded.stream { break }
            return .init(data: Data([1]), name: "Lily", maker: "ElevenLabs")
        }))
        #expect(r.phase == .loading)
        hw.state.outputs = [speaker]
        loaded.continuation.yield()
        try await until { r.phase != .loading }
        #expect(r.phase == .paused && player.time == 0)
        r.toggle()
        #expect(r.phase == .playing)
        r.stop()
    }

    /// The headphones that the Mac uses by itself go away.
    @Test func automaticHeadphonesThatGoPauseToo() async throws {
        let (a, hw, d) = make()
        hw.state.systemOutput = "pods"
        let r = SpeechReader(devices: a, defaults: d) { _ in SilentPlayer(duration: 30) }
        r.read("Hello there.", item: "m", title: "Ada", voice: SpeechVoice(server: { _ in .init(data: Data([1]), name: "Lily", maker: "ElevenLabs") }))
        try await until { r.phase == .playing }
        hw.state.outputs = [speaker]
        #expect(r.phase == .paused)
        r.stop()
    }

    /// An iPhone never lists what it plays through, so a new route is no loss.
    private final class Phone: StandInHardware {
        var route = AudioDevice(id: "built-in", name: "Speaker") { didSet { onChange?() } }
        override func current(_ direction: AudioDirection) -> AudioDevice? { route }
    }

    @Test func newHeadphonesOnAPhoneDoNotPause() async throws {
        let d = scratchDefaults(), phone = Phone(SpeechStandIn())
        phone.state.outputs = [speaker]
        let r = SpeechReader(devices: AudioDevices(hardware: phone, defaults: d), defaults: d) { _ in SilentPlayer(duration: 30) }
        r.read("Hello there.", item: "m", title: "Ada", voice: SpeechVoice(server: { _ in .init(data: Data([1]), name: "Lily", maker: "ElevenLabs") }))
        try await until { r.phase == .playing }
        phone.route = podsOut
        #expect(r.phase == .playing)
        r.stop()
    }
}

@MainActor
struct SpeechReaderTests {
    final class Log { var players: [SilentPlayer] = [] }
    struct Broke: LocalizedError { var errorDescription: String? { "The ElevenLabs account has no credits left." } }

    func reader(_ log: Log, seconds: Double = 0.05) -> SpeechReader {
        let d = scratchDefaults()
        return SpeechReader(devices: AudioDevices(hardware: StandInHardware(SpeechStandIn()), defaults: d), defaults: d) { _ in
            log.players.append(SilentPlayer(duration: seconds))
            return log.players.last!
        }
    }

    @Test func readsAllPiecesAndEnds() async throws {
        let log = Log(), r = reader(log)
        r.read((1...30).map { "This is sentence number \($0)." }.joined(separator: " "), item: "m", title: "Ada", voice: SpeechVoice(server: { _ in .init(data: Data([1]), name: nil, maker: "OpenAI") }))
        #expect(r.phase == .loading && r.item == "m")
        try await until { r.phase == .idle }
        #expect(log.players.count > 1 && r.item == nil && r.problem == nil)
    }

    @Test func pauseSpeedAndStop() async throws {
        let log = Log(), r = reader(log, seconds: 20)
        r.read("Hello.", item: "m", title: "Ada", voice: SpeechVoice(server: { _ in .init(data: Data([1]), name: nil, maker: "OpenAI") }))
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
        var fail: (@MainActor (any Error) -> Void)?
        func start(_ onBuffer: @escaping @Sendable (AVAudioPCMBuffer) -> Void, onFailure: @escaping @MainActor (any Error) -> Void) throws { starts += 1; fail = onFailure }
        func restart() throws { restarts += 1; if broken { throw SpeechProblem.noMicrophone } }
        func stop() { stops += 1 }
    }

    final class FakeRecognizer: Recognizer {
        var say: (@MainActor (String, Bool) -> Void)?
        var last: String?
        var error: SpeechProblem?
        func prepare(onStep: @escaping @MainActor (String) -> Void) async throws { if let error { throw error } }
        var breakOff: (@MainActor (any Error) -> Void)?
        func start(onWords: @escaping @MainActor (String, Bool) -> Void, onFailure: @escaping @MainActor (any Error) -> Void) async throws { say = onWords; breakOff = onFailure }
        nonisolated func feed(_ buffer: AVAudioPCMBuffer) {}
        func finish() async throws { if let last { say?(last, true) } }
        func cancel() {}
    }

    @Test func wordsComeLiveAndBecomeFinal() async {
        let hw = StandInHardware(SpeechStandIn()), devices = AudioDevices(hardware: hw, defaults: scratchDefaults())
        let d = Dictation(devices: devices), input = FakeInput(), rec = FakeRecognizer()
        var seen: [String] = [], ended = 0
        d.onText = { seen.append($0) }
        d.onEnd = { ended += 1 }
        await d.start(rec, input, [SpokenTerm(term: "Nguyen", heard: ["when"])])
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
        let hw = StandInHardware(SpeechStandIn()), devices = AudioDevices(hardware: hw, defaults: scratchDefaults())
        let d = Dictation(devices: devices), input = FakeInput(), rec = FakeRecognizer()
        await d.start(rec, input, [])
        rec.say?("Half a", false)
        rec.last = "Half a sentence"
        input.broken = true
        hw.state.inputs = [AudioDevice(id: "x", name: "X")]
        try await until { d.phase == .idle }
        #expect(d.problem == .noMicrophone && d.text == "Half a sentence")
    }

    private func dictation(_ state: SpeechStandIn = .init(), quietLimit: Duration = .seconds(45)) -> Dictation {
        Dictation(devices: AudioDevices(hardware: StandInHardware(state), defaults: scratchDefaults()), quietLimit: quietLimit)
    }

    /// The same microphone cannot start again: nobody chose another one.
    @Test func aMicrophoneThatStopsByItselfEndsIt() async throws {
        let d = dictation(), input = FakeInput(), rec = FakeRecognizer()
        await d.start(rec, input, [])
        rec.say?("Half a", false)
        rec.last = "Half a sentence"
        input.fail?(SpeechProblem.microphoneFailed("busy"))
        try await until { d.phase == .idle }
        #expect(d.problem == .microphoneFailed("busy") && d.text == "Half a sentence" && input.stops > 0)
    }

    @Test func recognitionThatBreaksOffEndsItAtOnce() async {
        let d = dictation(), input = FakeInput(), rec = FakeRecognizer()
        await d.start(rec, input, [])
        rec.say?("What I said", false)
        rec.breakOff?(SpeechProblem.recognitionFailed("busy"))
        #expect(d.phase == .idle && d.problem == .recognitionFailed("busy") && d.text == "What I said" && input.stops > 0)
    }

    @Test func aForgottenMicrophoneCloses() async throws {
        let d = dictation(quietLimit: .milliseconds(120)), input = FakeInput()
        await d.start(FakeRecognizer(), input, [])
        #expect(d.phase == .listening)
        try await until { d.phase == .idle }
        #expect(input.stops > 0 && d.problem == nil)
    }

    @Test func problemsHaveWords() async {
        var denied = SpeechStandIn()
        denied.permission = .denied
        let refused = dictation(denied), rec = FakeRecognizer()
        await refused.start(rec, FakeInput(), [])
        #expect(refused.phase == .idle && refused.problem == .microphoneDenied && refused.problem?.settingsURL != nil)
        let d = dictation()
        rec.error = .languageMissing("Klingon")
        await d.start(rec, FakeInput(), [])
        #expect(d.problem == .languageMissing("Klingon") && d.problem?.settingsURL == nil)
    }

    @Test func joinKeepsPunctuation() {
        #expect(Dictation.join("Hello", ", you") == "Hello, you")
        #expect(Dictation.join("Hello.", "(yes)") == "Hello. (yes)")
        #expect(Dictation.join("", "Hi") == "Hi")
    }
}

func scratchDefaults() -> UserDefaults { UserDefaults(suiteName: "acorn.test.\(UUID().uuidString)")! }

@MainActor
func until(_ limit: Double = 30, _ cond: () -> Bool) async throws {
    let end = ContinuousClock.now + .seconds(limit)
    while !cond() {
        try #require(ContinuousClock.now < end)
        try await Task.sleep(for: .milliseconds(10))
    }
}

@MainActor
struct VoiceRecorderTests {
    /// Gives out sound at once: a tone, or silence.
    final class Tone: DictationInput {
        var volume: Float, stops = 0, rate = 48000.0
        private var give: (@Sendable (AVAudioPCMBuffer) -> Void)?
        var fail: (@MainActor (any Error) -> Void)?
        init(volume: Float) { self.volume = volume }
        func start(_ onBuffer: @escaping @Sendable (AVAudioPCMBuffer) -> Void, onFailure: @escaping @MainActor (any Error) -> Void) throws { give = onBuffer; fail = onFailure }
        func restart() throws {}
        func stop() { stops += 1 }
        func play(seconds: Int) {
            let format = AVAudioFormat(standardFormatWithSampleRate: rate, channels: 1)!, frames = Int(rate / 10)
            for _ in 0..<(seconds * 10) {
                let b = AVAudioPCMBuffer(pcmFormat: format, frameCapacity: AVAudioFrameCount(frames))!
                b.frameLength = AVAudioFrameCount(frames)
                for i in 0..<frames { b.floatChannelData![0][i] = volume * sin(Float(i) * 0.05) }
                give?(b)
            }
        }
    }

    private func recorder(_ state: SpeechStandIn = .init()) -> VoiceRecorder {
        VoiceRecorder(devices: AudioDevices(hardware: StandInHardware(state), defaults: scratchDefaults()))
    }

    @Test func enoughSpeechMakesARecording() async throws {
        let r = recorder(), input = Tone(volume: 0.3)
        await r.start(input)
        #expect(r.phase == .recording)
        input.play(seconds: 10)
        try await until { r.seconds > 9 }
        #expect(r.phase == .recording && r.sound == nil)
        input.play(seconds: 11)
        try await until { r.phase == .done }
        let sound = try #require(r.sound)
        #expect(sound.prefix(4) == Data("RIFF".utf8) && input.stops == 1)
        // 21 seconds, 16 kHz, 16 bits, and the 44 bytes of the header.
        #expect(abs(sound.count - 44 - 21 * 32000) < 3200)
    }

    @Test func silenceDoesNotCount() throws {
        let tape = Tape(), input = Tone(volume: 0)
        try input.start({ tape.hear($0) }, onFailure: { _ in })
        input.play(seconds: 30)
        #expect(tape.seconds == 0)
        input.volume = 0.3
        input.play(seconds: 2)
        #expect(abs(tape.seconds - 2) < 0.2)
    }

    /// The headset goes: the next sound comes from another microphone.
    @Test func anotherMicrophoneGoesOnTheSameTape() throws {
        let tape = Tape(), input = Tone(volume: 0.3)
        try input.start({ tape.hear($0) }, onFailure: { _ in })
        input.play(seconds: 1)
        input.rate = 16000
        input.play(seconds: 1)
        #expect(abs(tape.seconds - 2) < 0.2)
    }

    @Test func aCancelledRecordingLeavesNothing() async {
        let r = recorder(), input = Tone(volume: 0.3)
        await r.start(input)
        input.play(seconds: 1)
        r.cancel()
        #expect(r.phase == .idle && r.sound == nil && input.stops == 1)
    }

    /// Nobody can teach a voice to a microphone that is gone.
    @Test func aMicrophoneThatStopsByItselfEndsIt() async {
        let r = recorder(), first = Tone(volume: 0.3), second = Tone(volume: 0.3)
        await r.start(first)
        first.fail?(SpeechProblem.microphoneFailed("busy"))
        #expect(r.phase == .idle && r.problem == .microphoneFailed("busy") && r.sound == nil && first.stops == 1)
        await r.start(second)
        // Too late: this is another recording.
        first.fail?(SpeechProblem.microphoneFailed("busy"))
        #expect(r.phase == .recording && r.problem == nil)
        r.cancel()
    }

    @Test func aDeniedMicrophoneIsAProblem() async {
        var denied = SpeechStandIn()
        denied.permission = .denied
        let r = recorder(denied)
        await r.start(Tone(volume: 0))
        #expect(r.phase == .idle && r.problem == .microphoneDenied)
    }
}
