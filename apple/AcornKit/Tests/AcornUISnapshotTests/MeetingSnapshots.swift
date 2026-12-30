import AcornBlob
import SwiftUI
import Testing
@testable import AcornKit
@testable import AcornUI
import AcornFixtures

@MainActor
@Suite("Meeting pictures", .serialized, .pictures)
struct MeetingSnapshots {
    let p = Snapshot.platform
    #if os(macOS)
    let sizes: [(String, CGSize)] = [("", CGSize(width: 1240, height: 820)), ("-960", CGSize(width: 960, height: 680)), ("-640", CGSize(width: 640, height: 480))]
    let sheet = CGSize(width: 520, height: 560)
    #else
    let sizes: [(String, CGSize)] = [("", CGSize(width: 402, height: 874)), ("-375", CGSize(width: 375, height: 667))]
    let sheet = CGSize(width: 402, height: 874)
    #endif

    private var all: Bool { ProcessInfo.processInfo.environment["ACORN_MEETING_LOOKS"] == "all" }

    private func looks(_ name: String, _ size: CGSize, settle: Double = 0.9, @ViewBuilder _ view: () -> some View) async {
        var list: [(String, AcornTheme, CGFloat, Snapshot.Schemes)] = [("", .acorn, 1, .both)]
        if all { list += [("-quiet", .quiet, 1, .both), ("-glass", .glass, 1, .both), ("-text", .acorn, 1.2, .light)] }
        for (suffix, theme, scale, schemes) in list {
            await Snapshot.record("\(p)-meet-\(name)\(suffix)", size: size, schemes: schemes, settle: settle, look: Look(theme: theme, scale: scale)) { view().font(TextScale.font(size: 13, weight: nil, design: nil)).dynamicTypeSize(scale > 1 ? .xLarge : .large) }
        }
    }

    private func stage(fresh: Bool = false, recorder: Bool = true) async -> (AppModel, AcornStore, FakeRecorder) {
        let app = await Stage.app(fresh: fresh)
        let store = app.store!
        await store.meetings.load()
        await store.meetings.loadSetup()
        await store.meetings.loadUpcoming(refresh: false)
        let r = FakeRecorder(sources: p == "macos" ? [.mac, .room] : [.room])
        app.recordings.attach(store)
        if recorder { app.recordings.recorder = r }
        app.showsInspector = false
        return (app, store, r)
    }

    @ViewBuilder private func screen(_ app: AppModel, _ item: SidebarItem) -> some View {
        #if os(macOS)
        FlatWindow().environment(app).environment(app.store!).onAppear { app.selection = item }
        #else
        NavigationStack {
            switch item {
            case .meeting(let id): MeetingView(meetingId: id, standalone: true)
            default: MeetingsView()
            }
        }
        .recordingStrip()
        .environment(app).environment(app.store!)
        #endif
    }

    @Test func list() async {
        let (app, _, _) = await stage()
        for (n, s) in sizes { await looks("list\(n)", s) { screen(app, .library(.meetings)) } }
        #if os(iOS)
        await looks("list-tall", CGSize(width: 402, height: 2100)) { screen(app, .library(.meetings)) }
        #else
        await looks("list-tall", CGSize(width: 960, height: 1700)) { screen(app, .library(.meetings)) }
        #endif
    }

    @Test func firstMeeting() async {
        let (app, _, _) = await stage(fresh: true)
        for (n, s) in sizes { await looks("first\(n)", s) { screen(app, .library(.meetings)) } }
    }

    @Test func donePage() async throws {
        let (app, store, _) = await stage()
        try await store.meetings.open("mtg_kitchen")
        for (n, s) in sizes {
            app.meetingTarget = nil
            await looks("notes\(n)", s) { screen(app, .meeting("mtg_kitchen")) }
        }
        #if os(macOS)
        let narrow = Array(sizes.dropFirst())
        #else
        let narrow = sizes
        #endif
        for (n, s) in narrow {
            await looks("transcript\(n)", s) { screen(app, .meeting("mtg_kitchen")).onAppear { app.meetingTarget = MeetingTarget(meetingId: "mtg_kitchen", atMs: 104_000) } }
        }
    }

    @Test func statePages() async {
        let (app, _, _) = await stage()
        for id in ["mtg_live", "mtg_waiting", "mtg_processing", "mtg_failed", "mtg_captions", "mtg_planned", "mtg_cancelled"] {
            await looks("page-" + id.dropFirst(4), sizes[p == "macos" ? 1 : 0].1) { screen(app, .meeting(id)) }
        }
        await looks("page-live-small", sizes.last!.1) { screen(app, .meeting("mtg_live")) }
        #if os(iOS)
        for (n, s) in sizes { await looks("page-live-largest-text\(n)", s) { screen(app, .meeting("mtg_live")).dynamicTypeSize(.accessibility5) } }
        #endif
    }

    @Test func strips() async {
        let (app, _, r) = await stage()
        let size = p == "macos" ? CGSize(width: 960, height: 300) : CGSize(width: 402, height: 420)
        func shot(_ name: String) async { await looks("strip-\(name)", size) { screen(app, p == "macos" ? .inbox : .library(.meetings)) } }
        if p == "macos" {
            r.call = DetectedCall(id: "c", app: "Slack", appId: "x")
            await shot("call")
            r.call = nil
        }
        app.recordings.show(.unfinished)
        await shot("unfinished")
        app.recordings.show(.sending(0.4), title: "Huddle with Priya")
        await shot("sending")
        app.recordings.show(.failed(AcornError(code: "disk_full", message: "The server’s disk is full.", hint: "Delete something, then try again.")), title: "Huddle with Priya")
        await shot("failed")
        app.recordings.discard(app.recordings.jobs[0])
        _ = await app.recordings.start(p == "macos" ? .mac : .room, title: "Huddle")
        r.elapsed = 754
        await shot("recording-elsewhere")
        #if os(macOS)
        await looks("sidebar-recording", sizes[0].1) { screen(app, .inbox) }
        r.pause()
        await looks("sidebar-paused", sizes[0].1) { screen(app, .inbox) }
        r.resume()
        #endif
        let writer = app.recordingBotId
        if let writer { app.open(chat: writer) }
        func shotAtTheBot(_ name: String) async {
            await looks("strip-\(name)", size) { screen(app, p == "macos" ? writer.map(SidebarItem.bot) ?? .inbox : .library(.meetings)) }
        }
        await shotAtTheBot("recording")
        r.warning = "The microphone is silent"
        await shotAtTheBot("warning")
        r.warning = nil
        r.pause()
        await shotAtTheBot("paused")
    }

    @Test func languageOfARecording() async throws {
        let (app, store, r) = await stage()
        let job = try #require(await app.recordings.start(p == "macos" ? .mac : .room))
        try await until("the meeting is there") { job.meetingId != nil }
        let meeting = try #require(store.meetings.meeting(job.meetingId)), lines = store.meetings.transcript(meeting.id)
        r.elapsed = 754
        for (name, language) in [("detecting", RecordingLanguage.detecting), ("detected", .hearing("de")), ("downloading", .downloading("de"))] {
            r.language = language
            for (n, s) in sizes.dropFirst(p == "macos" ? 1 : 0) { await looks("language-\(name)\(n)", CGSize(width: s.width - (p == "macos" ? 240 : 0), height: 420)) { LivePage(meeting: app.recordings.asHere(meeting), lines: lines, target: .constant(nil)).background(AcornColor.canvas).environment(app).environment(store) } }
        }
    }

    @Test func sheets() async {
        let (app, store, r) = await stage()
        func shot(_ name: String, _ size: CGSize? = nil, @ViewBuilder _ v: () -> some View) async { await looks("sheet-\(name)", size ?? sheet) { v().environment(app).environment(store) } }
        await shot("send") { SendBotSheet(link: "https://meet.google.com/abc-defg-hij") }
        await shot("record") { RecordSheet() }
        r.permissions = [.microphone: .notAsked, .systemAudio: .denied]
        await shot("record-ask") { RecordSheet() }
        await shot("speaker") { SpeakerSheet(meetingId: "mtg_kitchen", speakerId: store.meetings.meeting("mtg_kitchen")!.speakers.last!.id) }
        await shot("rewrite") { RewriteSheet(meeting: store.meetings.meeting("mtg_kitchen")!) }
    }

    @Test func settings() async {
        let (app, store, _) = await stage()
        let size = CGSize(width: p == "macos" ? 640 : 375, height: 1750)
        await looks("settings", size) { ScrollView { MeetingSettingsView().padding(16) }.environment(app).environment(store) }
        let setup = MeetingFixtures.setup
        for (name, j) in [("none", MeetingJoiner(state: .notSetUp, message: "Not set up", hint: "Acorn sets up a program on your server that joins calls. It needs about 5 GB of space and 10 to 20 minutes, once.", canInstall: true)),
                          ("command", MeetingJoiner(state: .notSetUp, message: "Not set up", hint: "Acorn may not use Docker on the server. Run this command there.", command: "acorn meetings setup")),
                          ("installing", MeetingJoiner(state: .installing, step: "Downloading Attendee", progress: 0.35)),
                          ("unreachable", MeetingJoiner(state: .unreachable, own: true, message: "Attendee does not answer.", hint: "Is Docker running?", canInstall: true)),
                          ("update", MeetingJoiner(state: .ready, own: true, message: "Ready", hint: "This Acorn is made for version 1.4. Set it up again to update.", canInstall: true, seats: .init(total: 3, busy: 1), platforms: .init(meet: true, teams: true, webex: true))),
                          ("error", MeetingJoiner(state: .error, own: true, message: "The download stopped.", hint: "Check the server’s connection.", canInstall: true))] {
            var s = setup
            s.joiner = j
            await looks("joiner-\(name)", CGSize(width: size.width, height: 330)) {
                ScrollView { MeetingSettingsView().padding(16) }.environment(app).environment(store).onAppear { store.meetings.show(setup: s) }
                    .task { try? await Task.sleep(for: .seconds(0.3)); store.meetings.show(setup: s) }
            }
        }
    }

    @Test func cards() async {
        let (app, store, _) = await stage()
        let bot = store.bots[0]
        await looks("cards", CGSize(width: p == "macos" ? 620 : 375, height: 900)) {
            VStack(alignment: .leading, spacing: 14) {
                ForEach(MeetingFixtures.cards, id: \.meetingId) { MeetingCardView(item: store.thread(for: bot).items.first!, data: $0, bot: bot) }
                Spacer(minLength: 0)
            }
            .padding(12).environment(app).environment(store)
        }
    }

    @Test func deleted() async throws {
        let (app, store, _) = await stage()
        let id = "mtg_deleted"
        await #expect(throws: AcornError.self) { try await store.meetings.open(id) }
        await looks("page-deleted", sizes[p == "macos" ? 1 : 0].1) { screen(app, .meeting(id)) }
        await looks("page-gone", sizes[p == "macos" ? 1 : 0].1) { screen(app, .meeting("mtg_long_gone")) }
        let bot = store.bots[0]
        var card = MeetingFixtures.cards.first { $0.meetingId == "mtg_kitchen" }!
        card.meetingId = id
        await looks("card-deleted", CGSize(width: p == "macos" ? 620 : 375, height: 120)) {
            MeetingCardView(item: store.thread(for: bot).items.first!, data: card, bot: bot).padding(12).environment(app).environment(store)
        }
    }
}
