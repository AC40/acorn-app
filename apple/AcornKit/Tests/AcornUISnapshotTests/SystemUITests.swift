import AcornFixtures
import AcornBlob
import AcornKit
import SwiftUI
import Testing
import UniformTypeIdentifiers
import WidgetKit
@testable @_spi(Tools) import AcornUI

private func space() -> SharedSpace { SharedSpace(root: FileManager.default.temporaryDirectory.appendingPathComponent("acorn-ui-\(UUID().uuidString)")) }

@Suite("App lock")
struct AppLockTests {
    private func lock(_ s: AppLockSettings, _ auth: FakeAuthenticator = FakeAuthenticator(), seen: AppLockMark? = AppLockMark(left: true)) -> AppLock {
        let sp = space()
        sp.writeSettingsFromApp(SharedSettings(lock: s))
        if let seen { sp.write(seen, to: .lastSeen) }
        return AppLock(space: sp, authenticator: auth)
    }

    @Test func startsLockedAndOpensAfterTheCheck() async {
        let auth = FakeAuthenticator(answers: .cancelled), l = lock(AppLockSettings(isOn: true, delay: .now), auth)
        #expect(l.isLocked)
        await l.unlockIfWanted()
        #expect(l.isLocked && auth.asked == 1)
        await l.unlockIfWanted()
        #expect(auth.asked == 1)
        auth.result = .passed
        await l.unlock()
        #expect(!l.isLocked)
        #expect(!l.space.isLocked)
    }

    @Test func locksWhenLeftAndCoversTheAppSwitcher() async {
        let l = lock(AppLockSettings(isOn: true, delay: .now))
        await l.unlock()
        l.resigned()
        #expect(l.isCovered && !l.isLocked)
        l.returned()
        #expect(!l.isCovered && !l.isLocked)
        l.left()
        #expect(l.isLocked && l.space.isLocked)
    }

    @Test func aDelayLetsTheUserComeBack() async {
        let l = lock(AppLockSettings(isOn: true, delay: .fiveMinutes))
        #expect(!l.isLocked)
        l.left()
        l.returned()
        #expect(!l.isLocked)
        l.left()
        l.space.write(AppLockMark(at: Date() - 301, uptime: AppLockMark.uptimeNow - 301, left: true), to: .lastSeen)
        l.returned()
        #expect(l.isLocked)
    }

    @Test func aScreenThatGoesOffStartsNoNewDelay() {
        let l = lock(AppLockSettings(isOn: true, delay: .fiveMinutes))
        l.left()
        l.space.write(AppLockMark(at: Date() - 301, uptime: AppLockMark.uptimeNow - 301, left: true), to: .lastSeen)
        l.left()
        #expect(l.space.isLocked)
        l.returned()
        #expect(l.isLocked)
    }

    @Test func withoutHidingNothingIsCoveredButItStillLocks() async {
        let l = lock(AppLockSettings(isOn: true, delay: .now, hidesContent: false))
        await l.unlock()
        l.resigned()
        #expect(!l.isCovered)
        l.left()
        #expect(l.isLocked)
    }

    @Test func turningItOffNeedsTheOwner() async {
        let auth = FakeAuthenticator(answers: .cancelled), l = lock(AppLockSettings(isOn: true, delay: .hour), auth)
        await #expect(throws: AppLock.ChangeError.notConfirmed) { try await l.setOn(false) }
        #expect(l.settings.isOn && l.space.settings.lock.isOn)
        await #expect(throws: AppLock.ChangeError.notConfirmed) { try await l.setHidesContent(false) }
        auth.result = .passed
        try? await l.setOn(false)
        #expect(!l.space.settings.lock.isOn)
        let none = lock(AppLockSettings(), FakeAuthenticator(.none))
        await #expect(throws: AppLock.ChangeError.noPasscode) { try await none.setOn(true) }
    }

    @Test func aDeviceWithoutACodeCannotLockItsOwnerOut() async {
        let l = lock(AppLockSettings(isOn: true, delay: .now), FakeAuthenticator(answers: .unavailable))
        await l.unlock()
        #expect(!l.isLocked && !l.settings.isOn && l.turnedOffNotice)
    }

    @Test func lockNowLocksTheOtherProcessesToo() async {
        let l = lock(AppLockSettings(isOn: true, delay: .hour))
        #expect(!l.isLocked)
        l.lockNow()
        #expect(l.isLocked && l.space.isLocked)
        async let opened = l.waitUntilUnlocked(limit: .seconds(5))
        try? await Task.sleep(for: .milliseconds(20))
        await l.unlock()
        #expect(await opened)
        l.lockNow()
        #expect(await l.waitUntilUnlocked(limit: .milliseconds(20)) == false)
    }

    @Test func noActionRunsWhileLocked() async {
        let app = AppModel(store: Fixtures.store()), hub = SystemHub(space: space(), shared: nil, authenticator: FakeAuthenticator(), transport: FixtureTransport())
        hub.start(app: app, covers: false)
        #expect(app.canPerform(.palette) && !app.canPerform(.lock))
        try? await hub.lock.setOn(true)
        #expect(app.canPerform(.lock))
        #expect(app.perform(.lock))
        #expect(app.isLocked && AppAction.allCases.allSatisfy { !app.canPerform($0) })
    }
}

@Suite("Controls and widgets that were placed")
struct PlacedKindTests {
    @Test func keepTheirIds() {
        #expect(ControlKind.allCases.map(\.id) == ["app.acorn.control.talk", "app.acorn.control.ask", "app.acorn.control.record"])
        #expect(WidgetKind.allCases.map(\.id) == ["app.acorn.widget.approvals", "app.acorn.widget.unread", "app.acorn.widget.bot", "app.acorn.widget.routines"])
    }
}

@Suite("System hub")
struct SystemHubTests {
    private final class Spotlight { var shown: SpotlightNames? }

    @Test func spotlightLosesAllNamesWhenTheLockHidesThemOrTheUserSignsOut() async throws {
        let app = AppModel(store: Fixtures.store()), hub = SystemHub(space: space(), shared: nil, authenticator: FakeAuthenticator(), transport: FixtureTransport())
        let spotlight = Spotlight()
        hub.showInSpotlight = { spotlight.shown = $0 }
        hub.start(app: app, covers: false)
        try await hub.lock.setOn(true)
        #expect(hub.lock.hidesOutside && spotlight.shown == .nothing)
        try await hub.lock.setOn(false)
        spotlight.shown = nil
        try app.signOut(#require(app.store?.account))
        try await until("the names are gone") { spotlight.shown == .nothing }
    }

    @Test func theSharedSignInFollowsTheApp() async throws {
        let app = AppModel(store: Fixtures.store()), shared = InMemoryCredentialStore(), sp = space()
        let hub = SystemHub(space: sp, shared: shared, authenticator: FakeAuthenticator(), transport: FixtureTransport())
        hub.start(app: app, covers: false)
        #expect(shared.loadAccounts() == app.accounts)
        #expect(sp.settings.activeAccount == app.store?.account.id)
        for f in try FileManager.default.contentsOfDirectory(at: sp.root, includingPropertiesForKeys: nil) where f.pathExtension == "json" {
            #expect(!(try String(contentsOf: f, encoding: .utf8)).contains("\"token\""))
        }
        try app.signOut(#require(app.store?.account))
        try await until("the shared sign-in is gone") { shared.loadAccounts().isEmpty && sp.settings.activeAccount == nil }
    }
}

extension SystemHubTests {
    @Test func theLockTakesAwayWhatCanBeReadWithoutIt() async throws {
        let app = AppModel(store: Fixtures.store()), sp = space()
        let hub = SystemHub(space: sp, shared: nil, authenticator: FakeAuthenticator(), transport: FixtureTransport())
        var indexed: [SpotlightNames] = []
        hub.showInSpotlight = { indexed.append($0) }
        hub.start(app: app, covers: false)
        sp.write(Glance(accountId: "a", date: Date(), approvals: []), to: .glance)
        try await hub.lock.setOn(true)
        #expect(sp.read(.glance, as: Glance.self) == nil)
        #expect(!indexed.isEmpty && indexed.allSatisfy { $0 == .nothing })
    }
}

@Suite("Share sheet")
struct ShareSheetTests {
    @Test func takesTextLinksAndFiles() async throws {
        let stage = try ShareOutbox(space: space()).stage()
        let file = FileManager.default.temporaryDirectory.appendingPathComponent("Plan \(UUID().uuidString.prefix(4)).pdf")
        try Data("%PDF-1.4".utf8).write(to: file)
        let page = NSExtensionItem(), text = NSExtensionItem(), files = NSExtensionItem()
        page.attributedContentText = NSAttributedString(string: "A page")
        page.attachments = [NSItemProvider(object: URL(string: "https://example.com/x")! as NSURL)]
        text.attachments = [NSItemProvider(object: "Two\nlines" as NSString)]
        files.attachments = [try #require(NSItemProvider(contentsOf: file))]
        let c = await ShareExtractor(stage: stage).read([page, text, files])
        #expect(c.links == [.init(url: URL(string: "https://example.com/x")!, title: "A page")])
        #expect(c.texts == ["Two\nlines"])
        #expect(c.files.map(\.name) == [file.lastPathComponent])
        #expect(c.files.first?.mimeType == "application/pdf")
        #expect(try Data(contentsOf: stage.url(of: try #require(c.files.first))) == Data("%PDF-1.4".utf8))
        #expect(c.problems.isEmpty)
    }

    @Test func aLongTextBecomesAFile() async throws {
        let i = NSExtensionItem()
        i.attachments = [NSItemProvider(object: String(repeating: "word ", count: 20_000) as NSString)]
        let c = await ShareExtractor(stage: try ShareOutbox(space: space()).stage()).read([i])
        #expect(c.texts.isEmpty && c.files.first?.name == "Shared text.txt")
    }

    @Test func aLockedAppShowsNoBots() async {
        let s = space()
        s.writeSettingsFromApp(SharedSettings(lock: AppLockSettings(isOn: true, delay: .now)))
        let auth = FakeAuthenticator(answers: .cancelled)
        let m = ShareSheetModel(space: s, credentials: InMemoryCredentialStore([Fixtures.account]), authenticator: auth, transport: FixtureTransport())
        await m.start { _ in ShareContent(texts: ["Hello"]) }
        #expect(m.phase == .locked && m.chats.isEmpty && auth.asked == 1)
        auth.result = .passed
        await m.unlock()
        #expect(m.phase == .ready && !m.chats.isEmpty && m.content.texts == ["Hello"])
    }

    @Test func aNoteGoesOutAlsoWhenThereWasNoRoomAtFirst() async throws {
        let s = space(), blocker = s.root.appendingPathComponent("Staging")
        try FileManager.default.createDirectory(at: s.root, withIntermediateDirectories: true)
        try Data().write(to: blocker)
        let m = ShareSheetModel(space: s, credentials: InMemoryCredentialStore([Fixtures.account]), authenticator: FakeAuthenticator(), transport: FixtureTransport())
        await m.start { _ in ShareContent() }
        #expect(m.phase == .ready && m.content.problems.count == 1)
        m.note = "Hello"
        m.chosen = try #require(m.chats.first).id
        m.send()
        #expect(m.phase == .ready && m.content.problems.count == 1)
        try FileManager.default.removeItem(at: blocker)
        m.send()
        #expect(m.phase == .sending(0) && ShareOutbox(space: s).items().map(\.text) == ["Hello"])
        m.delete()
    }

    @Test func withoutASignInItSaysSo() async {
        let m = ShareSheetModel(space: space(), credentials: InMemoryCredentialStore(), authenticator: FakeAuthenticator(), transport: FixtureTransport())
        await m.start { _ in ShareContent() }
        #expect(m.phase == .signedOut)
    }
}

@Suite("Widgets")
struct WidgetTests {
    @Test func aPlacedWidgetIsFoundAgainByItsId() {
        #expect(WidgetKind.allCases.map(\.id) == ["app.acorn.widget.approvals", "app.acorn.widget.unread", "app.acorn.widget.bot", "app.acorn.widget.routines"])
    }

    @Test func aTapOpensTheOneRequestThatIsStillOpen() {
        let now = Date()
        func request(_ id: String, expires: TimeInterval) -> GlanceApproval {
            GlanceApproval(id: id, chatId: "b1", botName: "Pip", avatar: nil, text: "go", createdAt: now - 60, expiresAt: now + expires)
        }
        func tap(_ list: [GlanceApproval]) -> URL {
            AcornWidgetView(kind: .approvals, family: .systemSmall, result: .ready(Glance(accountId: "a", date: now, approvals: list), isLive: true), now: now).tap
        }
        let open = request("open", expires: 60), old = request("old", expires: -1)
        #expect(tap([old, open]) == open.link.url)
        #expect(tap([old]) == DeepLink.inbox.url)
        #expect(tap([open, request("other", expires: 60)]) == DeepLink.inbox.url)
    }
}

@Suite("System pictures", .serialized, .pictures)
struct SystemPictures {
    static func glance() async -> Glance {
        let store = Fixtures.store()
        await store.refreshAll()
        return store.glance
    }

    static func size(_ f: WidgetFamily) -> CGSize {
        switch f {
        case .systemSmall: CGSize(width: 158, height: 158)
        case .systemMedium: CGSize(width: 338, height: 158)
        case .systemLarge: CGSize(width: 338, height: 354)
        #if os(iOS)
        case .accessoryCircular: CGSize(width: 72, height: 72)
        case .accessoryInline: CGSize(width: 234, height: 26)
        #endif
        default: CGSize(width: 160, height: 72)
        }
    }

    private func tile(_ kind: WidgetKind, _ f: WidgetFamily, _ r: GlanceResult) -> some View {
        let isHome = f == .systemSmall || f == .systemMedium || f == .systemLarge
        let size = Self.size(f)
        return AcornWidgetView(kind: kind, family: f, result: r)
            .padding(isHome ? 16 : 0)
            .frame(width: size.width, height: size.height)
            .background { SolidPage() }
            .clipShape(RoundedRectangle(cornerRadius: 24))
    }

    private func row(_ kind: WidgetKind, _ r: GlanceResult, _ families: [WidgetFamily]) -> some View {
        let shown = families.filter { kind.families.contains($0) }
        return HStack(alignment: .top, spacing: 18) {
            ForEach(shown, id: \.self) { f in tile(kind, f, r) }
        }
    }

    private func sheet(_ results: [(String, GlanceResult)], families: [WidgetFamily]) -> some View {
        let all = results.map(\.1)
        return VStack(alignment: .leading, spacing: 18) {
            ForEach(WidgetKind.allCases, id: \.self) { kind in
                ForEach(all.indices, id: \.self) { i in row(kind, all[i], families) }
            }
        }
        .padding(20).background(Color.gray.opacity(0.5))
    }

    @Test func widgets() async {
        let g = await Self.glance()
        for theme in AcornTheme.allCases {
            await Snapshot.record("widgets-\(theme.rawValue)", size: CGSize(width: 930, height: 1480), look: Look(theme: theme)) { sheet([("full", .ready(g, isLive: true))], families: [.systemSmall, .systemMedium, .systemLarge]) }
        }
        let empty = Glance(accountId: "", date: Date() - 4000)
        await Snapshot.record("widgets-states", size: CGSize(width: 580, height: 4300), schemes: .light) {
            sheet([("old", .ready(g, isLive: false)), ("empty", .ready(empty, isLive: false)), ("out", .signedOut), ("refused", .refused), ("hidden", .hidden), ("none", .unreachable)], families: [.systemSmall, .systemMedium])
        }
        await Snapshot.record("widgets-large-text", size: CGSize(width: 930, height: 1480), schemes: .light) {
            sheet([("full", .ready(g, isLive: true))], families: [.systemSmall, .systemMedium, .systemLarge]).dynamicTypeSize(.xxxLarge)
        }
        #if os(iOS)
        await Snapshot.record("widgets-lock", size: CGSize(width: 560, height: 800), schemes: .dark) {
            sheet([("full", .ready(g, isLive: true)), ("hidden", .hidden)], families: [.accessoryCircular, .accessoryRectangular, .accessoryInline])
        }
        #endif
    }

    @Test func lockScreens() async {
        for theme in AcornTheme.allCases {
            let l = AppLock(space: space(), authenticator: FakeAuthenticator(.touchID))
            l.show(locked: true)
            await Snapshot.record("lock-\(theme.rawValue)", size: CGSize(width: 402, height: 700), look: Look(theme: theme)) { AppLockScreen(lock: l) }
        }
        let l = AppLock(space: space(), authenticator: FakeAuthenticator(.passcode))
        l.show(locked: true, problem: "Authentication failed. Try again in a minute.")
        await Snapshot.record("lock-problem-large-text", size: CGSize(width: 375, height: 500), schemes: .light) { AppLockScreen(lock: l).dynamicTypeSize(.accessibility3) }
        await Snapshot.record("lock-menubar", size: CGSize(width: 320, height: 180)) { AppLockScreen(lock: l, isSmall: true) }
        await Snapshot.record("lock-cover", size: CGSize(width: 402, height: 700), schemes: .light) { AppLockScreen(lock: l, isCover: true) }
    }

    #if os(macOS)
    @Test func quickMessage() async throws {
        let app = AppModel(store: Fixtures.store()), hub = SystemHub(space: space(), shared: nil, authenticator: FakeAuthenticator(.touchID), transport: FixtureTransport())
        hub.start(app: app, covers: false)
        try await hub.lock.setOn(true)
        for theme in AcornTheme.allCases {
            hub.lock.show(locked: false)
            await Snapshot.record("quick-\(theme.rawValue)", size: CGSize(width: 680, height: 620), look: Look(theme: theme)) { QuickMessageCenter.shared.content(app) }
            hub.lock.show(locked: true)
            await Snapshot.record("quick-locked-\(theme.rawValue)", size: CGSize(width: 680, height: 620), look: Look(theme: theme)) { QuickMessageCenter.shared.content(app) }
        }
    }
    #endif

    @Test func lockSettings() async {
        for (name, kind, on) in [("off", AuthKind.faceID, false), ("on", .faceID, true), ("none", .none, false)] {
            let l = AppLock(space: space(), authenticator: FakeAuthenticator(kind))
            if on { try? await l.setOn(true) }
            await Snapshot.record("lock-settings-\(name)", size: CGSize(width: 402, height: 560)) { AppLockSettingsForm(lock: l).padding(16).frame(maxHeight: .infinity, alignment: .top) }
        }
    }

    @Test func shareSheets() async {
        let g = await Self.glance()
        var recents = ShareRecents()
        g.chats.suffix(2).forEach { recents.note($0.id) }
        let content = ShareContent(texts: ["The meeting moved to Thursday at ten."], links: [.init(url: URL(string: "https://example.com/news/a-long-address")!, title: "A page about oaks")],
                                   files: [ShareFile(name: "Offer.pdf", mimeType: "application/pdf", size: 840_221), ShareFile(name: "IMG_2041.heic", mimeType: "image/heic", size: 3_120_400)],
                                   problems: ["“Film.mov” is too large. A file can have at most 100 MB."])
        func model(_ p: ShareSheetModel.Phase, offline: Bool = false) -> ShareSheetModel {
            let m = ShareSheetModel(space: space(), credentials: nil, authenticator: FakeAuthenticator())
            m.show(p, content: content, chats: g.chats, recents: recents, offline: offline)
            return m
        }
        #if os(macOS)
        let size = CGSize(width: 420, height: 520)
        #else
        let size = CGSize(width: 402, height: 780)
        #endif
        for theme in AcornTheme.allCases {
            await Snapshot.record("share-\(theme.rawValue)", size: size, look: Look(theme: theme)) { ShareSheetView(model: model(.ready)) }
        }
        await Snapshot.record("share-offline-375", size: CGSize(width: 375, height: 667), schemes: .light) { ShareSheetView(model: model(.ready, offline: true)) }
        await Snapshot.record("share-large-text", size: CGSize(width: 402, height: 780), schemes: .light) { ShareSheetView(model: model(.ready)).dynamicTypeSize(.accessibility2) }
        #if os(macOS)
        for scale in [0.85, 1.5] {
            let look = Look(scale: scale)
            let size = await look.hold { _ in AcornTheme.shareSheetSize }
            await Snapshot.record("share-text-\(Int(scale * 100))", size: size, schemes: .light, look: look) { ShareSheetView(model: model(.ready)) }
        }
        #endif
        for (n, p) in [("sending", ShareSheetModel.Phase.sending(0.4)), ("sent", .sent), ("kept", .kept("The server isn't answering.")), ("refused", .refused("This bot is gone.", hint: "Choose another one.")), ("signedout", .signedOut), ("locked", .locked)] {
            await Snapshot.record("share-\(n)", size: size, schemes: .light) { ShareSheetView(model: model(p)) }
        }
    }

    @Test func activity() async {
        let start = Date() - 95
        let names = ["Juniper", "Otto", "Maximiliane", "Wren"]
        func bot(_ i: Int, _ phase: WorkState.Phase) -> WorkBot {
            WorkBot(phase: phase, chatId: "\(i)", name: names[i], avatar: Avatar(colors: AcornColor.blobPalettes[i], seed: 11 * i + 5), startedAt: start)
        }
        let nameless = [WorkState.Phase.waiting, .working, .done].map { WorkBot(phase: $0, chatId: nil, name: nil, avatar: nil, startedAt: start) }
        let mixed = [bot(0, .waiting), bot(1, .working), bot(2, .working), bot(3, .done)]
        let one: [(WorkState, Bool)] = [
            (WorkState(bots: [bot(0, .working)], detail: "Reads 3 files"), false), (WorkState(bots: [bot(0, .working)], detail: "Reads 3 files"), true),
            (WorkState(bots: [bot(0, .waiting)], detail: "send an email to the landlord"), false), (WorkState(bots: [bot(0, .done)]), false),
            (WorkState(bots: [nameless[1]]), false)]
        let several: [(WorkState, Bool)] = [
            (WorkState(bots: Array(mixed.prefix(2))), false), (WorkState(bots: mixed), false), (WorkState(bots: mixed), true),
            (WorkState(bots: Array(mixed.prefix(3)), count: 7), false), (WorkState(bots: nameless), false)]
        func list(_ states: [(WorkState, Bool)]) -> some View {
            VStack(spacing: 12) { ForEach(states.indices, id: \.self) { WorkActivityView(state: states[$0].0, isStale: states[$0].1).background(AcornColor.surface, in: RoundedRectangle(cornerRadius: 24)) } }.padding(12)
        }
        await Snapshot.record("activity", size: CGSize(width: 380, height: 520)) { list(one) }
        await Snapshot.record("activity-columns", size: CGSize(width: 380, height: 620)) { list(several) }
        await Snapshot.record("activity-columns-large-text", size: CGSize(width: 380, height: 780), schemes: .light) { list(several).dynamicTypeSize(.accessibility3) }
    }
}
