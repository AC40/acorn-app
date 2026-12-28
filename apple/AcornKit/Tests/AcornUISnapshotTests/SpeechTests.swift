import AcornFixtures
import AcornKit
import AcornSpeech
import SwiftUI
import Testing
@testable import AcornUI

/// Made-up microphones: a test never opens a real one and never makes a sound.
@MainActor
private enum MadeUpAudio {
    private static let file: URL = {
        let url = FileManager.default.temporaryDirectory.appending(path: "acorn-speech-tests-\(UUID()).json")
        setenv("ACORN_SPEECH_STANDIN", url.path, 1)
        return url
    }()

    /// Before anything asks for the devices: the stand-in is read once.
    static func use() throws {
        let raw = #"{"inputs":[{"id":"a","name":"Built-in Microphone"},{"id":"b","name":"Headset"}],"outputs":[{"id":"a","name":"Speakers"}],"systemInput":"a","systemOutput":"a","permission":"granted","words":"tell keys hello there","wordsPerSecond":40}"#
        try Data(raw.utf8).write(to: file, options: .atomic)
        // Without it the test would open the microphone of this Mac.
        try #require(SpeechStandIn.current?.words != nil)
    }
}

/// Dictation in the message field.
@MainActor
@Suite("Speech", .serialized)
struct SpeechTests {
    private func center() throws -> SpeechCenter {
        try MadeUpAudio.use()
        let defaults = UserDefaults(suiteName: "acorn-speech-\(UUID())")!
        return SpeechCenter(devices: AudioDevices(hardware: StandInHardware(), defaults: defaults), defaults: defaults)
    }

    /// A message field: what dictation writes comes back as a change, as in
    /// the real one.
    @MainActor final class Field {
        var text = ""
        var cursor = 0
        let state = ComposerDictation()
        let center: SpeechCenter
        init(_ center: SpeechCenter, _ text: String, cursor: Int) { self.center = center; self.text = text; self.cursor = cursor }
        func start(_ store: AcornStore) {
            state.start(text: text, cursor: cursor, center: center, store: store) { [weak self] t, c in
                guard let self else { return }
                text = t
                cursor = c
                state.textChanged(to: t, center: center)
            }
        }
        func type(_ t: String) { text = t; state.textChanged(to: t, center: center) }
    }

    @Test func wordsGoToTheCursorAndComeOutAgain() async throws {
        let store = await Stage.app().store!
        let field = Field(try center(), "Hi. Thanks!", cursor: 3)
        field.start(store)
        try await until("all words") { field.text.contains("there") }
        #expect(field.text == "Hi. tell keys hello there Thanks!")
        await field.state.stop(field.center)
        #expect(!field.state.isOn)
        #expect(field.state.showsBar)
        #expect(field.text == "Hi. tell keys hello there Thanks!")
        field.state.undo()
        #expect(field.text == "Hi. Thanks!")
        #expect(field.cursor == 3)
        #expect(!field.state.showsBar)
    }

    /// The iPhone shows it in the empty field, and VoiceOver reads it.
    @Test func statusSaysWhatDictationDoes() async throws {
        let store = await Stage.app().store!
        let field = Field(try center(), "", cursor: 0)
        field.start(store)
        #expect(field.state.status(.preparing("Loading English…")) == "Loading English…")
        #expect(field.state.status(.listening) == "Listening. Go ahead.")
        try await until("words") { !field.text.isEmpty }
        #expect(field.state.status(.listening) == "Listening…")
        await field.state.stop(field.center)
    }

    @Test func cancelTakesTheWordsOut() async throws {
        let store = await Stage.app().store!
        let field = Field(try center(), "Draft", cursor: 5)
        field.start(store)
        try await until("words") { field.text.count > 8 }
        field.state.discard(field.center)
        #expect(field.text == "Draft")
        #expect(!field.center.dictation.isActive)
    }

    @Test func typingInTheWordsStopsDictation() async throws {
        let store = await Stage.app().store!
        let field = Field(try center(), "", cursor: 0)
        field.start(store)
        try await until("words") { field.text.hasPrefix("tell keys") }
        field.type(field.text.replacingOccurrences(of: "keys", with: "Kees"))
        let mine = field.text
        try await until("stops") { !field.state.isOn }
        #expect(field.text == mine)
    }

    /// A server that takes the question and says nothing for a long time.
    nonisolated struct Silent: HTTPTransport {
        func send(_ request: URLRequest) async throws -> (Data, HTTPURLResponse) {
            try await Task.sleep(for: .seconds(60))
            throw URLError(.timedOut)
        }
    }

    @Test func dictationDoesNotWaitForTheServer() async throws {
        let field = Field(try center(), "", cursor: 0)
        field.start(AcornStore(account: Fixtures.account, transport: Silent()))
        try await until("words without the server's terms") { field.text.contains("there") }
        await field.state.stop(field.center)
    }

    /// The first field still waits for the names and terms.
    @Test(arguments: [true, false]) func anotherFieldTakesOverTheDictation(leaves: Bool) async throws {
        let center = try center(), store = AcornStore(account: Fixtures.account, transport: Silent())
        let first = Field(center, "One", cursor: 3), second = Field(center, "Two", cursor: 3)
        first.start(store)
        try await Task.sleep(for: .milliseconds(100))
        if leaves { first.state.leave(center) }
        second.start(store)
        #expect(!first.state.isOn && second.state.isOn)
        try await until("words") { second.text.contains("there") }
        #expect(second.text == "Two tell keys hello there" && first.text == "One")
        await second.state.stop(center)
    }

    @Test func voicesAreGroupedWithTheUsersLanguagesFirst() {
        func v(_ id: String, _ l: String) -> SystemVoice { SystemVoice.find(id) ?? SystemVoice(id: id, name: id, language: l, quality: 1) }
        let groups = SystemVoicePicker.groups([v("a", "ar-001"), v("b", "de-DE"), v("c", "en-GB"), v("d", "en-US")], preferred: ["de-DE", "en-GB"])
        #expect(groups.map { $0.voices.map(\.id) } == [["b"], ["c", "d"], ["a"]])
    }

    #if os(macOS)
    /// A window asks its content for the smallest size. A message that stands
    /// one letter per line there made the window thousands of points high.
    @Test func aProblemAboveTheFieldStaysLow() {
        let problem = AcornError(SpeechProblem.microphoneDenied)
        #expect(!problem.message.isEmpty)
        #expect(NSHostingController(rootView: ErrorMessageView(problem)).sizeThatFits(in: .zero).height < 200)
    }
    #endif
}

@MainActor
@Suite("Speech pictures", .serialized, .pictures)
struct SpeechPictures {
    let p = Snapshot.platform

    @Test func screens() async throws {
        try MadeUpAudio.use()
        let app = await Stage.app()
        let store = app.store!
        #if os(macOS)
        let size = CGSize(width: 700, height: 1500)
        #else
        let size = CGSize(width: 402, height: 1900)
        #endif
        await Snapshot.record("\(p)-settings-voice", size: size, schemes: .both, settle: 1.0) {
            ScrollView { SettingsSectionView(.voice).padding(16) }.background(AcornColor.canvas).environment(app).environment(store)
        }
        await Snapshot.record("\(p)-voice-term-sheet", size: Stage.sheet, settle: 0.8) {
            VoiceTermSheet(center: .shared, term: VoiceTerm(id: "t", term: "Kees", say: "Case", heard: ["keys", "case"])).environment(app).environment(store)
        }
        await Snapshot.record("\(p)-bot-voice", size: CGSize(width: Stage.sheet.width, height: 260), settle: 0.8) {
            BotVoiceGroup(bot: store.bot("pip")!).padding(16).environment(app).environment(store)
        }
        await Snapshot.record("\(p)-call-approvals", size: CGSize(width: Stage.sheet.width, height: 420), schemes: .dark, settle: 0.8) {
            CallApprovals(store: store, bot: store.pendingApprovals.first.flatMap { store.bot($0.botId) } ?? store.bots[0]).padding(16)
                .environment(app)
        }
    }

    /// Settings › Voice › Calls with other providers than ElevenLabs, and a
    /// call that waits for the address of the user's own server.
    @Test func voiceProviders() async throws {
        try MadeUpAudio.use()
        let app = await Stage.app()
        let store = app.store!
        let center = SpeechCenter.shared
        await center.loadInfo(store)
        func info(_ hears: String, _ speaks: String, ready: Bool) throws -> VoiceInfo {
            let settings = try JSONDecoder().decode(VoiceSettings.self, from: Data(#"{"voiceId":"a","model":"m","speed":1,"interruptions":true,"listenWith":"\#(hears)","speakWith":"\#(speaks)","openaiVoice":"marin","serverVoice":""}"#.utf8))
            return VoiceInfo(status: .init(state: ready ? .ready : .needsKey), settings: settings, providers: [
                .init(id: VoiceProvider.elevenLabs, name: "ElevenLabs", ready: true, exact: true),
                .init(id: VoiceProvider.openAI, name: "OpenAI", ready: ready),
                .init(id: VoiceProvider.ownServer, name: "Own server", ready: ready, exact: true),
            ])
        }
        for (name, hears, speaks) in [("openai", "openai", "openai"), ("own", "elevenlabs", "voice-server")] {
            let i = try info(hears, speaks, ready: true)
            await Snapshot.record("\(p)-voice-providers-\(name)", size: CGSize(width: Stage.sheet.width, height: 480), schemes: .both, settle: 0.8) {
                SettingsGroup("Calls") {
                    VoiceProviderRows(info: i) { _ in }
                    VoiceNameRow(title: "Transcription model", choices: ["Systran/faster-whisper-small"], value: "Systran/faster-whisper-small") { _ in }
                    VoiceNameRow(title: "Speech model", choices: [], value: "kokoro") { _ in }
                    VoiceTestRow(settings: i.settings)
                }
                .padding(16).environment(app).environment(store)
            }
        }
        center.set(try info("voice-server", "voice-server", ready: false))
        await Snapshot.record("\(p)-call-setup-own-server", size: Stage.sheet, schemes: .both, settle: 0.8) {
            CallSetupSheet(bot: store.bot("pip")!) {}.environment(app).environment(store)
        }
        await Snapshot.record("\(p)-voice-server-address", size: Stage.sheet, schemes: .both, settle: 0.8) {
            ProviderKeySheet(id: VoiceProvider.ownServer, kind: .voiceServer).environment(app).environment(store)
        }
    }

    /// Settings › Voice › Calls › Your voice, and the sheet that teaches it.
    @Test func voicePrint() async throws {
        try MadeUpAudio.use()
        let app = await Stage.app()
        let store = app.store!
        await Snapshot.record("\(p)-voice-print-row", size: CGSize(width: Stage.sheet.width, height: 260), schemes: .both, settle: 0.6) {
            SettingsGroup("Calls") {
                VoicePrintRow(print: VoicePrint(taught: false)) { _ in }
                VoicePrintRow(print: VoicePrint(taught: true, at: Date(timeIntervalSince1970: 1_798_170_000))) { _ in }
            }
            .padding(16).environment(app).environment(store)
        }
        let mixed = AcornError(code: "voice_print_mixed", message: "This did not sound like one voice all the time.", hint: "Try again in a quiet place, alone.")
        let states: [(String, VoiceRecorder, VoicePrintSheet.Step, AcornError?)] = [
            ("start", VoiceRecorder(phase: .idle), .reading, nil),
            ("reading", VoiceRecorder(phase: .recording, seconds: 8, level: 0.7), .reading, nil),
            ("learning", VoiceRecorder(phase: .done), .learning, nil),
            ("learned", VoiceRecorder(phase: .done), .learned, nil),
            ("mixed", VoiceRecorder(phase: .done), .reading, mixed),
            ("denied", VoiceRecorder(phase: .idle, problem: .microphoneDenied), .reading, nil),
        ]
        for (name, recorder, step, error) in states {
            await Snapshot.record("\(p)-voice-print-\(name)", size: Stage.sheet, schemes: .both, settle: 0.6) {
                VoicePrintSheet(recorder: recorder, step: step, error: error) { _ in }.environment(app).environment(store)
            }
        }
    }

    /// What stands before the first call, state by state.
    @Test func callSetup() async throws {
        try MadeUpAudio.use()
        let app = await Stage.app()
        let store = app.store!
        let center = SpeechCenter.shared
        await center.loadInfo(store) // the test has no server: only marks which one is meant
        let settings = try JSONDecoder().decode(VoiceSettings.self, from: Data(#"{"voiceId":"a","model":"m","speed":1,"interruptions":true,"answer":"name","callWords":[]}"#.utf8))
        let states: [(String, VoiceStatus, Bool)] = [
            ("key", .init(state: .needsKey), false),
            ("wait", .init(state: .settingUp, detail: "Installing the voice worker (1 of 3)"), false),
            ("ready", .init(state: .ready), true),
            ("slow", .init(state: .ready), false),
            ("error", .init(state: .error, message: "Voice mode could not be set up on the server.", hint: "No space left on the disk."), true),
        ]
        #if os(macOS)
        let size = CGSize(width: 480, height: 500)
        #else
        let size = Stage.sheet
        #endif
        for (name, status, follows) in states {
            center.set(VoiceInfo(status: status, settings: settings, followsTalk: follows))
            #expect(center.status(store) == status.state)
            await Snapshot.record("\(p)-call-setup-\(name)", size: size, schemes: .both, settle: 0.8) {
                CallSetupSheet(bot: store.bot("pip")!) {}.environment(app).environment(store)
            }
        }
        center.set(VoiceInfo(status: .init(state: .needsKey), settings: settings, followsTalk: false))
        app.onboarding.createdBot = store.bot("pip")
        await Snapshot.record("\(p)-onboarding-done-calls", size: Stage.main, settle: 1.0) {
            OnboardingView().environment(Stage.onboarding(.done, app: app)).environment(store)
        }
    }
}
