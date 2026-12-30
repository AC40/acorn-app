#if os(macOS)
import AcornFixtures
import AcornKit
import AppKit
import SwiftUI
import Testing
@testable import AcornUI

@MainActor @Suite("An open menu", .serialized)
struct SteadyMenuTests {
    @Test(arguments: MenuStand.Kind.allCases, [true, false])
    func itsItemsChangeOnlyWhenItIsNotOnScreen(kind: MenuStand.Kind, isOnScreen: Bool) async throws {
        let stand = try await MenuStand(kind)
        defer { stand.close() }
        let menu = try await stand.menu()
        #expect(!stand.isCurrent(menu))
        let before = ShownItem.all(in: menu), changes = MenuChanges(of: menu)
        let first = menu.items.flatMap { [$0] + ($0.submenu?.items ?? []) }
        defer { withExtendedLifetime(first) {} }
        #expect(!before.isEmpty)

        if isOnScreen {
            await stand.opens(menu)
            await stand.draws()
            #expect(ShownItem.all(in: menu) == before && changes.count == 0, "opening alone changed the menu")
        }
        var changed = false
        for step in stand.steps {
            step()
            await stand.draws()
            if ShownItem.all(in: menu) != before { changed = true }
        }
        #expect((changed || changes.count > 0) != isOnScreen, "\(changes.count) items were added or removed")

        if isOnScreen { stand.closes(menu) }
        let isCurrent = await stand.waits { stand.isCurrent(menu) }
        #expect(isCurrent)
    }

    @Test(arguments: [MenuStand.Kind.message, .task])
    func theMenuOfARowIsHeldToo(kind: MenuStand.Kind) async throws {
        let stand = try await MenuStand(kind)
        defer { stand.close() }
        let menu = try await stand.rowMenu(), before = menu.items.map(\.title)
        #expect(!stand.isCurrent(menu))
        await stand.opens(menu)
        for step in stand.steps {
            step()
            await stand.draws()
            #expect(stand.rowMenuNow()?.items.map(\.title) == before)
        }
        stand.closes(menu)
        let isCurrent = await stand.waits { stand.rowMenuNow().map { stand.isCurrent($0) } == true }
        #expect(isCurrent)
    }

    @Test(arguments: [MenuStand.Kind.message, .task])
    func aMenuThatOpensAgainBeforeARedrawIsOldButNeverRefilled(kind: MenuStand.Kind) async throws {
        let stand = try await MenuStand(kind)
        defer { stand.close() }
        let menu = try await stand.menu(), before = ShownItem.all(in: menu), changes = MenuChanges(of: menu), first = menu.items
        defer { withExtendedLifetime(first) {} }
        await stand.opens(menu)
        for step in stand.steps {
            step()
            await stand.draws()
        }
        stand.closes(menu)
        stand.opensAtOnce(menu)
        await stand.draws()
        #expect(ShownItem.all(in: menu) == before && changes.count == 0, "\(changes.count) items were added or removed")

        stand.closes(menu)
        let isCurrent = await stand.waits { stand.isCurrent(menu) }
        #expect(isCurrent)
        await stand.opens(menu)
        #expect(stand.isCurrent(menu))
        stand.closes(menu)
    }

    @Test func menusGoOnWhenNobodySaysThatOneClosed() async throws {
        let stand = try await MenuStand(.message, longestSilence: 0.2)
        defer { stand.close() }
        let menu = try await stand.menu()
        stand.opensAtOnce(menu)
        for step in stand.steps { step() }
        let isCurrent = await stand.waits { stand.isCurrent(menu) }
        #expect(isCurrent && !stand.tracking.isOnScreen)
    }

    @Test(arguments: [true, false])
    func aTaskThatRunsAgainIsNotDeleted(runsAgain: Bool) async throws {
        let stand = try await MenuStand(.task)
        defer { stand.close() }
        stand.store.apply(.taskUpdated(try TaskViewTests.task("t1", "failed", minute: 5)))
        stand.app.panel = .task("t1")
        let menu = try await stand.rowMenu(with: "Delete")
        let delete = try #require(menu.items.firstIndex { $0.title == "Delete" })
        await stand.opens(menu)
        if runsAgain { stand.store.apply(.taskUpdated(try TaskViewTests.task("t1", "running", minute: 6))) }
        await stand.draws()
        stand.closes(menu)
        menu.performActionForItem(at: delete)
        #expect((stand.app.panel == .task("t1")) == runsAgain)
    }
}

@MainActor
final class MenuStand {
    nonisolated enum Kind: CaseIterable, Sendable { case message, task, chat }

    let app: AppModel
    let store: AcornStore
    let steps: [() -> Void]
    let tracking: MenuTracking
    private let center = NotificationCenter()
    private let beat = Beat()
    private let beatMenu: NSMenu
    private let kind: Kind
    private let focus = ThreadFocus()
    private let window: NSWindow
    private let host: NSView
    private let items: AnyView

    init(_ kind: Kind, longestSilence: TimeInterval = 600) async throws {
        _ = NSApplication.shared
        let app = await Stage.app(), store = try #require(app.store), bot = try #require(store.bot("bot_pip"))
        self.app = app
        self.store = store
        self.kind = kind
        tracking = MenuTracking(center: center, longestSilence: longestSilence)
        beatMenu = NSHostingMenu(rootView: BeatItem(beat: beat))
        let content: AnyView, items: AnyView
        switch kind {
        case .message:
            let thread = store.thread(for: bot), seq = thread.lastSeq + 1, date = Date()
            focus.thread = thread
            func answer(_ status: ItemStatus, _ text: String) -> ServerEvent {
                .itemUpdated(Item(id: "answer", threadId: bot.threadId, seq: seq, kind: .assistantMessage, author: Author(type: .bot, id: bot.id),
                                  createdAt: date, status: status, text: text))
            }
            store.apply(answer(.streaming, "One"))
            let events = [answer(.streaming, "One two"), answer(.done, "One two three"), answer(.streaming, "One two"), answer(.done, "One two three")]
            steps = events.map { event in { store.apply(event) } }
            content = AnyView(Answer(thread: thread, bot: bot))
            items = AnyView(AnswerItems(thread: thread, bot: bot))
        case .task:
            store.apply(.taskUpdated(try TaskViewTests.task("t1", "running", minute: 1)))
            let tasks = try [("done", 2), ("running", 3), ("failed", 4)].map { try TaskViewTests.task("t1", $0.0, minute: $0.1) }
            steps = tasks.map { task in { store.apply(.taskUpdated(task)) } }
            content = AnyView(OneTask())
            items = AnyView(OneTaskItems())
        case .chat:
            store.apply(.chatListUpdated(ChatList()))
            let sorted = ChatList(pins: [bot.id], sections: [ChatSection(id: "work", name: "Work")])
            steps = [sorted, ChatList(), sorted].map { list in { store.apply(.chatListUpdated(list)) } }
            content = AnyView(Color.gray.tileMenu(radius: 8) { ChatMenuItems(chat: .bot(bot)) })
            items = AnyView(EmptyView())
        }
        self.items = AnyView(items.environment(\.menuTracking, tracking).environment(focus).environment(app).environment(store))
        window = NSWindow(contentRect: NSRect(x: -32000, y: -32000, width: 420, height: 160), styleMask: [.borderless], backing: .buffered, defer: false)
        window.isReleasedWhenClosed = false
        host = NSHostingView(rootView: content.frame(width: 420, height: 160)
            .environment(\.menuTracking, tracking).environment(focus).environment(app).environment(store))
        window.contentView = host
        window.orderBack(nil)
        beatMenu.update()
    }

    func close() { window.close() }

    func opens(_ menu: NSMenu) async {
        center.post(name: NSMenu.didBeginTrackingNotification, object: menu)
        let isOnScreen = await waits { tracking.isOnScreen }
        #expect(isOnScreen)
    }

    func opensAtOnce(_ menu: NSMenu) {
        center.post(name: NSMenu.didBeginTrackingNotification, object: menu)
        tracking.showed()
    }

    func closes(_ menu: NSMenu) { center.post(name: NSMenu.didEndTrackingNotification, object: menu) }

    @discardableResult
    func waits(_ isThere: () -> Bool) async -> Bool {
        let end = ContinuousClock.now + .seconds(10)
        while !isThere() {
            guard ContinuousClock.now < end else { return false }
            try? await Task.sleep(for: .milliseconds(10))
            host.layoutSubtreeIfNeeded()
        }
        return true
    }

    func draws() async {
        beat.count += 1
        let title = String(beat.count)
        let drew = await waits { beatMenu.items.first?.title == title }
        #expect(drew, "SwiftUI drew nothing")
        try? await Task.sleep(for: .milliseconds(20))
        host.layoutSubtreeIfNeeded()
    }

    func menu() async throws -> NSMenu {
        let menu: NSMenu
        if kind == .chat {
            await waits { tile(in: host)?.makeMenu != nil }
            menu = try #require(tile(in: host)?.makeMenu?())
        } else {
            menu = NSHostingMenu(rootView: items)
        }
        fill(menu)
        await draws()
        return menu
    }

    func rowMenu(with title: String? = nil) async throws -> NSMenu {
        var menu: NSMenu?
        await waits {
            menu = rowMenuNow()
            return menu.map { found in title == nil || found.items.contains { $0.title == title } } == true
        }
        return try #require(menu)
    }

    func rowMenuNow() -> NSMenu? {
        let menu = menuUnderThePointer()
        if let menu { fill(menu) }
        return menu
    }

    private func fill(_ menu: NSMenu) {
        menu.update()
        for item in menu.items { item.submenu?.update() }
    }

    func isCurrent(_ menu: NSMenu) -> Bool {
        fill(menu)
        let titles = menu.items.map(\.title), inside = menu.items.compactMap(\.submenu).flatMap { $0.items.map(\.title) }
        return switch kind {
        case .message: titles.contains("Read Aloud")
        case .task: titles.contains("Try Again") && !titles.contains("Stop")
        case .chat: titles.contains("Unpin") && inside.contains("Work")
        }
    }

    private func tile(in view: NSView) -> TileMenuView? {
        if let tile = view as? TileMenuView { return tile }
        for v in view.subviews { if let found = tile(in: v) { return found } }
        return nil
    }

    private func menuUnderThePointer() -> NSMenu? {
        let place = host.convert(NSPoint(x: host.bounds.midX, y: host.bounds.midY), to: nil)
        guard let press = NSEvent.mouseEvent(with: .rightMouseDown, location: place, modifierFlags: [], timestamp: ProcessInfo.processInfo.systemUptime,
                                             windowNumber: window.windowNumber, context: nil, eventNumber: 0, clickCount: 1, pressure: 1) else { return nil }
        var view = host.superview?.hitTest(place)
        while let v = view {
            if let menu = v.menu(for: press) { return menu }
            view = v.superview
        }
        return nil
    }
}

@Observable
private final class Beat {
    var count = 0
}

private struct BeatItem: View {
    var beat: Beat

    var body: some View { Button(String(beat.count)) {} }
}

private struct Answer: View {
    var thread: ThreadStore
    var bot: Bot

    var body: some View {
        if let item = thread.item("answer") {
            Text(item.text ?? "").frame(width: 400, height: 140).messageChrome(item, bot: bot)
        }
    }
}

private struct AnswerItems: View {
    var thread: ThreadStore
    var bot: Bot

    var body: some View {
        ReactionPalette(isMine: { _ in false }, toggle: { _ in }, showMore: {})
        Button("Copy") {}
        AnswerReading(thread: thread, bot: bot)
    }
}

private struct AnswerReading: View {
    var thread: ThreadStore
    var bot: Bot

    var body: some View {
        if let item = thread.item("answer") { ReadAloudButton(item: item, bot: bot) }
    }
}

private struct OneTaskItems: View {
    @Environment(AcornStore.self) private var store

    var body: some View {
        if let task = store.task("t1") { TaskMenuItems(task: task) }
    }
}

private struct OneTask: View {
    @Environment(AcornStore.self) private var store

    var body: some View {
        if let task = store.task("t1") { TaskRow(task: task) }
    }
}

private nonisolated struct ShownItem: Equatable {
    var id: ObjectIdentifier
    var title: String
    var isOn: Bool
    var inside: [ShownItem]

    @MainActor static func all(in menu: NSMenu) -> [ShownItem] {
        menu.items.map { item in
            ShownItem(id: ObjectIdentifier(item), title: item.title, isOn: item.state == .on, inside: item.submenu.map { all(in: $0) } ?? [])
        }
    }
}

private final class MenuChanges {
    private(set) var count = 0

    init(of menu: NSMenu) {
        for name in [NSMenu.didAddItemNotification, NSMenu.didRemoveItemNotification] {
            NotificationCenter.default.addObserver(self, selector: #selector(changed), name: name, object: menu)
        }
    }

    @objc private func changed() { count += 1 }
}
#endif
