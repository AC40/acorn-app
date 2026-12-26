import SwiftUI

// Chats and pages stay built when the reader leaves them.
//
// SwiftUI throws a page away when another one takes its place and builds it
// from nothing at the next visit: for a chat that is all its messages, each
// measured several times, and the message field, more than ten frames long.
// Most visits go back to a chat that was open a moment ago. So in the Mac's
// window each chat has a hosting view of its own, and the last few of them are
// put aside instead. One that is put aside is out of the window and does nothing,
// whatever its bot does, and catches up when it comes back.
//
// Not on the iPhone: there SwiftUI starts each page that was pushed from
// nothing, also one in a hosting view that was kept.

/// The visits of one kept page. An object that the page asks, not a value
/// that is handed down: a new value would draw the page once more each time it
/// is left, and again when it comes back.
@MainActor @Observable
final class PageVisit {
    /// Goes up with each visit.
    private(set) var number: Int
    /// False while the page is put aside, and until it has caught up when it
    /// comes back. For actions, not for drawing.
    @ObservationIgnored private(set) var isOn: Bool
    /// The page is in the window. Goes true before it is drawn there.
    @ObservationIgnored fileprivate private(set) var isOnShow = true
    /// Goes up each time the page comes into the window.
    fileprivate private(set) var shows = 0

    /// `ahead`: nobody has opened the page yet.
    init(ahead: Bool = false) {
        number = ahead ? 0 : 1
        isOn = !ahead
    }

    fileprivate func show() {
        guard !isOnShow else { return }
        isOnShow = true
        shows += 1
    }

    /// Before the page goes out of the window.
    fileprivate func hide() { isOnShow = false }

    /// After its `onDisappear`.
    fileprivate func end() { isOn = false }

    fileprivate func begin() {
        guard !isOn else { return }
        isOn = true
        number += 1
    }
}

extension EnvironmentValues {
    /// Nil in a page that is not kept: that one is on screen while it exists.
    @Entry var pageVisit: PageVisit?
    #if os(macOS)
    /// Where the pages of this window are kept (nil: nowhere).
    @Entry var pageKeeper: PageKeeper?
    #endif
}

/// What a large view holds, made anew only while its page is in the window. A
/// page put aside answers with what it held last and looks at nothing in the
/// store, so nothing that happens there costs it any time.
struct WhileOnShow<Content: View>: View {
    @ViewBuilder var content: () -> Content
    @Environment(\.pageVisit) private var visit
    @State private var last = Last()

    private final class Last { var content: Content? }

    var body: some View {
        // Read in any case: this is what makes it look again.
        let _ = visit?.shows
        if let visit, !visit.isOnShow, let content = last.content { return content }
        let new = content()
        if visit != nil { last.content = new }
        return new
    }
}

extension View {
    /// `task` for a page that may be built ahead: only while somebody looks at
    /// it, and after it has caught up.
    func visitTask(id: some Hashable, _ action: @escaping @MainActor () async -> Void) -> some View {
        modifier(VisitTask(id: AnyHashable(id), action: action))
    }
}

private struct VisitTask: ViewModifier {
    var id: AnyHashable
    var action: @MainActor () async -> Void
    @Environment(\.pageVisit) private var visit

    func body(content: Content) -> some View {
        content.task(id: [id, AnyHashable(visit?.number ?? 0)]) {
            if visit?.isOn ?? true { await action() }
        }
    }
}

#if os(macOS)
/// The pages of one window that were left last.
@MainActor
final class PageKeeper {
    /// Each takes a few megabytes. Most people talk to fewer bots in a day.
    static let limit = 12
    private var kept: [(id: String, host: NSView)] = []
    private var pressure: (any DispatchSourceMemoryPressure)?
    fileprivate let stage = PageStage.Floor()

    init() {
        let source = DispatchSource.makeMemoryPressureSource(eventMask: [.warning, .critical], queue: .main)
        source.setEventHandler { [weak self] in MainActor.assumeIsolated { self?.forget() } }
        source.activate()
        pressure = source
    }

    isolated deinit { pressure?.cancel() }

    func has(_ id: String) -> Bool { kept.contains { $0.id == id } }

    /// The page as it was left, once.
    fileprivate func take<Host: NSView>(_ id: String, as: Host.Type) -> Host? {
        guard let index = kept.firstIndex(where: { $0.id == id }) else { return nil }
        return kept.remove(at: index).host as? Host
    }

    fileprivate func put(_ host: NSView, id: String) {
        kept.removeAll { $0.id == id }
        kept.append((id, host))
        if kept.count > Self.limit { kept.removeFirst() }
    }

    func forget() { kept = [] }
}

/// A page that comes back as it was left. Without a keeper it is just the page.
/// `page` is made once and has to find what it shows itself (in the store).
struct KeptPage<Page: View>: View {
    var id: String
    /// The details of a chat are open beside it.
    var besideDetails = false
    /// Not to be shown yet, only built (`PagesAhead`).
    var ahead = false
    @ViewBuilder var page: Page
    @Environment(\.pageKeeper) private var keeper
    @Environment(AcornStore.self) private var store
    @Environment(AppModel.self) private var app
    @Environment(\.voiceModeView) private var voiceModeView
    @Environment(\.undoHost) private var undoHost
    @Environment(\.macWindowSize) private var windowSize

    var body: some View {
        if let keeper {
            // The page lies under the bars itself, as it would without this.
            PageSlot(pageId: id, besideDetails: besideDetails, ahead: ahead, page: surrounded, around: .init(undoHost: undoHost, windowSize: windowSize), keeper: keeper)
                .id(id).ignoresSafeArea()
        } else {
            page.id(id)
        }
    }

    /// What the page gets from the window. Named one by one: a hosting view
    /// starts with an empty environment, and the whole of it handed over
    /// counts as new each time, for every view in the page.
    private var surrounded: some View {
        page
            .environment(\.voiceModeView, voiceModeView)
            .environment(\.undoHost, undoHost)
            .environment(\.macWindowSize, windowSize)
            .environment(store)
            .environment(app)
            .modifier(ThemedPage())
    }
}

/// What of the window a page has to hear of when it changes.
private struct PageSurroundings: Equatable {
    var undoHost: UUID?
    var windowSize: CGSize
}

/// A chat on the Mac. It finds its bot or group itself: `KeptPage`
/// hands a page over once, not again with each new status.
struct ChatPage: View {
    var id: String
    @Environment(AcornStore.self) private var store

    var body: some View {
        WhileOnShow {
            if let chat = store.chat(id) { ChatThread(chat: chat) }
        }
    }
}

struct KeptPageRoot<Page: View>: View {
    var page: Page
    var visit: PageVisit
    var body: some View { page.environment(\.pageVisit, visit) }
}

/// Where the kept pages of a window are shown, always in this one view: SwiftUI
/// starts a hosting view that comes back in another place from nothing, with all
/// its state gone. In the window once, behind the `KeptPage`s that use it.
struct PageStage: NSViewRepresentable {
    var keeper: PageKeeper

    final class Floor: NSView {
        override var isFlipped: Bool { true }

        /// How large the last page with the details beside it was, and the last one without.
        fileprivate var sizes: [Bool: CGSize] = [:]
        /// A page just came on show, and the details may still open or close
        /// beside it.
        private var settles = false

        override func resizeSubviews(withOldSize oldSize: NSSize) {
            guard !settles else { return }
            fit()
            // Another window size, or the details were moved: ask again.
            sizes = [:]
        }

        /// A page gets the size it will have, not that of the page before it:
        /// a chat is narrower than the Inbox by the details beside it, and was
        /// laid out twice each time it was opened.
        fileprivate func expect(_ page: NSView, besideDetails: Bool) {
            page.frame = CGRect(origin: .zero, size: size(besideDetails: besideDetails))
            settles = true
            DispatchQueue.main.async { [self] in
                settles = false
                fit()
                sizes[besideDetails] = bounds.size
            }
        }

        fileprivate func size(besideDetails: Bool) -> CGSize {
            if let size = sizes[besideDetails], size.height == bounds.height, size.width > 0 { size } else { bounds.size }
        }

        private func fit() {
            for page in subviews where page.frame != bounds { page.frame = bounds }
        }
    }

    func makeNSView(context: Context) -> Floor { keeper.stage }
    func updateNSView(_ floor: Floor, context: Context) {}
    func sizeThatFits(_ proposal: ProposedViewSize, nsView: Floor, context: Context) -> CGSize? {
        proposal.replacingUnspecifiedDimensions(by: CGSize(width: 400, height: 400))
    }
}

private final class PageHost<Page: View>: NSHostingView<KeptPageRoot<Page>> {
    var around: PageSurroundings?

    convenience init(_ page: Page, around: PageSurroundings, visit: PageVisit) {
        self.init(rootView: KeptPageRoot(page: page, visit: visit))
        self.around = around
    }

    required init(rootView: KeptPageRoot<Page>) {
        super.init(rootView: rootView)
        // The page fills its place: nobody asks how large it wants to be.
        sizingOptions = []
    }

    @available(*, unavailable) required init?(coder: NSCoder) { fatalError() }

    /// `hidden`: it is built and measured, and not seen.
    func show(on stage: PageStage.Floor, besideDetails: Bool, hidden: Bool = false) {
        rootView.visit.show()
        isHidden = hidden
        stage.addSubview(self)
        if hidden { frame.size = stage.size(besideDetails: besideDetails) } else { stage.expect(self, besideDetails: besideDetails) }
        needsLayout = true
    }

    /// Out of the window, but not into another view: that would start it from
    /// nothing. SwiftUI lays nothing out for it there and still asks its large
    /// views what they hold (see `WhileOnShow`).
    func putAside() {
        // The keyboard does not stay in a field that nobody sees.
        if let window, let view = window.firstResponder as? NSView, view.isDescendant(of: self) { window.makeFirstResponder(nil) }
        rootView.visit.hide()
        removeFromSuperview()
        // After its `onDisappear`, which waits for the end of the update that
        // took the page away.
        DispatchQueue.main.async { [visit = rootView.visit] in visit.end() }
    }
}

/// Stands for the page in the layout of the window: while it is there, the
/// page is on show on the stage behind it.
private struct PageSlot<Page: View>: NSViewRepresentable {
    var pageId: String
    var besideDetails: Bool
    var ahead: Bool
    var page: Page
    var around: PageSurroundings
    var keeper: PageKeeper

    final class Slot: NSView {
        var host: PageHost<Page>?
        var leave: () -> Void = {}
        /// Clicks go to the page itself.
        override func hitTest(_ point: NSPoint) -> NSView? { nil }
    }

    func makeNSView(context: Context) -> Slot {
        let slot = Slot()
        slot.leave = { [weak slot, keeper, pageId] in
            guard let host = slot?.host else { return }
            slot?.host = nil
            host.putAside()
            keeper.put(host, id: pageId)
        }
        guard !ahead else {
            // Not in the middle of the window's own update.
            DispatchQueue.main.async { [weak slot] in slot?.host = built() }
            return slot
        }
        let kept = keeper.take(pageId, as: PageHost<Page>.self)
        let host = kept ?? PageHost(page, around: around, visit: PageVisit())
        host.show(on: keeper.stage, besideDetails: besideDetails)
        slot.host = host
        // After the first layout: what changed meanwhile goes in while the page
        // is still off, so that a "find" that was meant for another chat is not
        // for this one.
        if kept != nil { DispatchQueue.main.async { [visit = host.rootView.visit] in visit.begin() } }
        return slot
    }

    private func built() -> PageHost<Page> {
        let host = PageHost(page, around: around, visit: PageVisit(ahead: true))
        host.show(on: keeper.stage, besideDetails: besideDetails, hidden: true)
        return host
    }

    func updateNSView(_ slot: Slot, context: Context) {
        // A page that is given a new value is computed anew, after the window was.
        guard let host = slot.host, host.around != around else { return }
        host.around = around
        withTransaction(context.transaction) { host.rootView.page = page }
    }

    func sizeThatFits(_ proposal: ProposedViewSize, nsView: Slot, context: Context) -> CGSize? {
        proposal.replacingUnspecifiedDimensions(by: CGSize(width: 400, height: 400))
    }

    static func dismantleNSView(_ slot: Slot, coordinator: ()) { slot.leave() }
}

/// Builds the pages that are likely to be opened next, one by one while the
/// reader does nothing: the Inbox and the first chats of the sidebar. They
/// open as fast as one that was open before.
struct PagesAhead: View {
    @Environment(\.pageKeeper) private var keeper
    @Environment(AcornStore.self) private var store
    @Environment(AppModel.self) private var app
    /// Chats have their details beside them.
    var details: Bool
    @State private var next: SidebarItem?

    static let chats = 8

    var body: some View {
        // A container: a task on a `Group` belongs to what is in it.
        ZStack {
            switch next {
            case .inbox: KeptPage(id: "inbox", ahead: true) { InboxView() }
            case .bot(let id), .group(let id): KeptPage(id: id, besideDetails: details, ahead: true) { ChatPage(id: id) }
            default: EmptyView()
            }
        }
        .frame(width: 0, height: 0)
        .task { await build() }
    }

    private func build() async {
        try? await Task.sleep(for: .seconds(2))
        for item in [.inbox] + app.chatLayout.visible.prefix(Self.chats).map(\.sidebarItem) {
            while !Task.isCancelled, !Self.isQuiet { try? await Task.sleep(for: .milliseconds(500)) }
            guard !Task.isCancelled, let keeper else { return }
            guard item != app.selection, !keeper.has(item.pageId) else { continue }
            next = item
            // Its first layout, and what follows from it.
            try? await Task.sleep(for: .milliseconds(250))
            next = nil
        }
    }

    /// No key, click or movement for a moment: a page takes a tenth of a second.
    private static var isQuiet: Bool {
        guard NSApp.isActive, let any = CGEventType(rawValue: ~0) else { return true }
        return CGEventSource.secondsSinceLastEventType(.combinedSessionState, eventType: any) > 1.5
    }
}

private extension SidebarItem {
    var pageId: String {
        switch self {
        case .bot(let id), .group(let id): id
        default: "inbox"
        }
    }
}
#endif
