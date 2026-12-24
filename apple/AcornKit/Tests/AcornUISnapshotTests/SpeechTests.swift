import AcornFixtures
import AcornKit
import AcornSpeech
import SwiftUI
import Testing
@testable import AcornUI

/// Dictation in the message field and the voice screens, with made-up
/// microphones: a test never opens a real one and never makes a sound.
@MainActor
@Suite("Speech", .serialized)
struct SpeechTests {
    let p = Snapshot.platform

    /// Sets the stand-in before anything reads it.
    private static let standIn: URL = {
        let url = FileManager.default.temporaryDirectory.appending(path: "acorn-speech-tests-\(UUID()).json")
        write(words: "tell keys hello there", to: url)
        setenv("ACORN_SPEECH_STANDIN", url.path, 1)
        return url
    }()

    private static func write(words: String, to url: URL) {
        let raw = #"{"inputs":[{"id":"a","name":"Built-in Microphone"},{"id":"b","name":"Headset"}],"outputs":[{"id":"a","name":"Speakers"}],"systemInput":"a","systemOutput":"a","permission":"granted","words":"\#(words)","wordsPerSecond":40}"#
        try? Data(raw.utf8).write(to: url, options: .atomic)
    }

    private func center() throws -> SpeechCenter {
        _ = Self.standIn
        // Without it the test would open the microphone of this Mac.
        try #require(SpeechStandIn.current?.words != nil)
        let defaults = UserDefaults(suiteName: "acorn-speech-\(UUID())")!
        return SpeechCenter(devices: AudioDevices(hardware: StandInHardware(), defaults: defaults), defaults: defaults)
    }

    private func wait(_ what: String, _ done: () -> Bool) async {
        for _ in 0..<200 where !done() { try? await Task.sleep(for: .milliseconds(20)) }
        #expect(done(), "\(what)")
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
        await wait("all words") { field.text.contains("there") }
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

    @Test func cancelTakesTheWordsOut() async throws {
        let store = await Stage.app().store!
        let field = Field(try center(), "Draft", cursor: 5)
        field.start(store)
        await wait("words") { field.text.count > 8 }
        field.state.discard(field.center)
        #expect(field.text == "Draft")
        #expect(!field.center.dictation.isActive)
    }

    @Test func typingInTheWordsStopsDictation() async throws {
        let store = await Stage.app().store!
        let field = Field(try center(), "", cursor: 0)
        field.start(store)
        await wait("words") { field.text.hasPrefix("tell keys") }
        field.type(field.text.replacingOccurrences(of: "keys", with: "Kees"))
        let mine = field.text
        await wait("stops") { !field.state.isOn }
        #expect(field.text == mine)
    }

    @Test func voicesAreGroupedWithTheUsersLanguagesFirst() {
        func v(_ id: String, _ l: String) -> SystemVoice { SystemVoice.find(id) ?? SystemVoice.sample(id, l) }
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

    @Test func screens() async {
        _ = Self.standIn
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

    /// What stands before the first call, state by state.
    @Test func callSetup() async throws {
        _ = Self.standIn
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
