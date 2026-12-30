import SwiftUI

@MainActor @Observable
final class PageVisit {
    private(set) var number: Int
    @ObservationIgnored private(set) var isOn: Bool
    @ObservationIgnored fileprivate private(set) var isOnShow = true
    fileprivate private(set) var shows = 0

    init(ahead: Bool = false) {
        number = ahead ? 0 : 1
        isOn = !ahead
    }

    fileprivate func show() {
        guard !isOnShow else { return }
        isOnShow = true
        shows += 1
    }

    fileprivate func hide() { isOnShow = false }

    fileprivate func end() { isOn = false }

    fileprivate func begin() {
        guard !isOn else { return }
        isOn = true
        number += 1
    }
}

extension EnvironmentValues {
    @Entry var pageVisit: PageVisit?
    #if os(macOS)
    @Entry var pageKeeper: PageKeeper?
    #endif
}

struct WhileOnShow<Content: View>: View {
    @ViewBuilder var content: () -> Content
    @Environment(\.pageVisit) private var visit
    @State private var last = Last()

    private final class Last { var content: Content? }

    var body: some View {
        let _ = visit?.shows
        if let visit, !visit.isOnShow, let content = last.content { return content }
        let new = content()
        if visit != nil { last.content = new }
        return new
    }
}

extension View {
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
@MainActor
final class PageKeeper {
    static let limit = 12
    private var kept: [(id: String, host: NSView)] = []
    private var pressure: (any DispatchSourceMemoryPressure)?
    fileprivate let stage = PageStage.Floor()

    init(forgetsWhenMemoryIsLow: Bool = true) {
        guard forgetsWhenMemoryIsLow else { return }
        let source = DispatchSource.makeMemoryPressureSource(eventMask: [.warning, .critical], queue: .main)
        source.setEventHandler { [weak self] in MainActor.assumeIsolated { self?.forget() } }
        source.activate()
        pressure = source
    }

    isolated deinit { pressure?.cancel() }

    func has(_ id: String) -> Bool { kept.contains { $0.id == id } }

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

struct KeptPage<Page: View>: View {
    var id: String
    var besideDetails = false
    var ahead = false
    @ViewBuilder var page: Page
    @Environment(\.pageKeeper) private var keeper
    @Environment(AcornStore.self) private var store
    @Environment(AppModel.self) private var app
    @Environment(\.voiceModeView) private var voiceModeView
    @Environment(\.undoHost) private var undoHost
    @Environment(\.macWindowSize) private var windowSize
    @Environment(\.sidebarSlide) private var sidebarSlide

    var body: some View {
        if let keeper {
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
            .environment(\.sidebarSlide, sidebarSlide)
            .environment(store)
            .environment(app)
            .scrollEdgeEffectHidden(true, for: .top)
            .modifier(ThemedPage())
    }
}

private struct PageSurroundings: Equatable {
    var undoHost: UUID?
    var windowSize: CGSize
}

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

        fileprivate var sizes: [Bool: CGSize] = [:]
        private var settles = false

        override func resizeSubviews(withOldSize oldSize: NSSize) {
            guard !settles else { return }
            fit()
            sizes = [:]
        }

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
        sizingOptions = []
    }

    @available(*, unavailable) required init?(coder: NSCoder) { fatalError() }

    func show(on stage: PageStage.Floor, besideDetails: Bool, hidden: Bool = false) {
        rootView.visit.show()
        isHidden = hidden
        stage.addSubview(self)
        if hidden { frame.size = stage.size(besideDetails: besideDetails) } else { stage.expect(self, besideDetails: besideDetails) }
        needsLayout = true
    }

    func putAside() {
        if let window, let view = window.firstResponder as? NSView, view.isDescendant(of: self) { window.makeFirstResponder(nil) }
        rootView.visit.hide()
        removeFromSuperview()
        // After its `onDisappear`, which waits for the end of the update that
        // took the page away.
        DispatchQueue.main.async { [visit = rootView.visit] in visit.end() }
    }
}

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
            DispatchQueue.main.async { [weak slot] in slot?.host = built() }
            return slot
        }
        let kept = keeper.take(pageId, as: PageHost<Page>.self)
        let host = kept ?? PageHost(page, around: around, visit: PageVisit())
        host.show(on: keeper.stage, besideDetails: besideDetails)
        slot.host = host
        if kept != nil { beginAfterFirstLayout(host.rootView.visit) }
        return slot
    }

    private func beginAfterFirstLayout(_ visit: PageVisit) {
        DispatchQueue.main.async { visit.begin() }
    }

    private func built() -> PageHost<Page> {
        let host = PageHost(page, around: around, visit: PageVisit(ahead: true))
        host.show(on: keeper.stage, besideDetails: besideDetails, hidden: true)
        return host
    }

    func updateNSView(_ slot: Slot, context: Context) {
        guard let host = slot.host, host.around != around else { return }
        host.around = around
        withTransaction(context.transaction) { host.rootView.page = page }
    }

    func sizeThatFits(_ proposal: ProposedViewSize, nsView: Slot, context: Context) -> CGSize? {
        proposal.replacingUnspecifiedDimensions(by: CGSize(width: 400, height: 400))
    }

    static func dismantleNSView(_ slot: Slot, coordinator: ()) { slot.leave() }
}

struct PagesAhead: View {
    @Environment(\.pageKeeper) private var keeper
    @Environment(AcornStore.self) private var store
    @Environment(AppModel.self) private var app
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
            try? await Task.sleep(for: .milliseconds(250))
            next = nil
        }
    }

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
