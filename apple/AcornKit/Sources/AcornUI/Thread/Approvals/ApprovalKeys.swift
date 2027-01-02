import SwiftUI

struct ApprovalKeys {
    var holder: String?
    var shownTask: String?
    var page: [String] = []
    var readAlone: Set<String> = []
    var read: @MainActor (String) -> Void = { _ in }
    var keepAlone: @MainActor (String) -> Void = { _ in }
    var isInSight: @MainActor (String, Bool) -> Void = { _, _ in }
    var shortcuts = CustomShortcuts()

    func shortcut(_ action: AppAction, for id: String) -> KeyboardShortcut? {
        holder == id ? shortcuts.combo(for: action)?.keyboardShortcut : nil
    }

    func hint(_ text: String, _ action: AppAction, for id: String) -> String {
        holder == id ? shortcuts.hint(text, for: action) : text
    }

    #if os(macOS)
    @MainActor static var event: () -> NSEvent? = { NSApplication.shared.currentEvent }
    @MainActor static var isHeldDown: Bool { event().map { $0.type == .keyDown && $0.isARepeat } ?? false }
    #else
    static let isHeldDown = false
    #endif

    static func candidates(_ waiting: [ApprovalRequest]) -> [String] {
        ApprovalGroup.groups(waiting).flatMap(\.requests).filter { $0.isPermission && $0.state == .pending }.map(\.id)
    }
}

extension EnvironmentValues {
    @Entry var approvalKeys = ApprovalKeys()
}

extension View {
    func approvalKeys(for waiting: [ApprovalRequest], tasks: [ApprovalRequest] = [], in window: ApprovalKeyring? = nil, besideChat: Bool = false,
                      isFarUp: Bool = false) -> some View {
        modifier(ApprovalKeysOnPage(waiting: waiting, tasks: tasks, window: window, besideChat: besideChat, isFarUp: isFarUp))
    }

    func tellsIfInSight(_ requests: [String]) -> some View { modifier(TellsIfInSight(requests: requests)) }
}

private struct ApprovalKeysOnPage: ViewModifier {
    var waiting: [ApprovalRequest]
    var tasks: [ApprovalRequest]
    var window: ApprovalKeyring?
    var besideChat: Bool
    var isFarUp: Bool
    @AppStorage(CustomShortcuts.key) private var shortcuts = CustomShortcuts()
    @Environment(\.pageVisit) private var visit
    @State private var id = UUID()
    @State private var ownRing = ApprovalKeyring()
    @State private var shownTask: String?
    @State private var outOfSight: Set<String> = []

    private var ring: ApprovalKeyring { window ?? ownRing }

    private var page: ApprovalKeyring.Page {
        let task = TaskApprovals.shown(tasks, last: shownTask)
        let own = ApprovalKeys.candidates(waiting).filter { tasks.isEmpty || !isFarUp && !outOfSight.contains($0) }
        let visit = visit
        return .init(id: id, isBesideChat: besideChat, own: own, fromTasks: task.flatMap { ApprovalKeys.candidates([$0]).first }, isOn: { visit?.isOn ?? true })
    }

    func body(content: Content) -> some View {
        let page = page, holder = ring.holder, shown = TaskApprovals.shown(tasks, last: shownTask)?.id
        content
            .environment(\.approvalKeys, ApprovalKeys(
                holder: holder?.page == id ? holder?.request : nil, shownTask: shown, page: (waiting + tasks).map(\.id), readAlone: ring.readAlone,
                read: { request in
                    if tasks.contains(where: { $0.id == request }) { shownTask = request }
                    ring.read(request, on: id)
                },
                keepAlone: { ring.keepAlone($0) },
                isInSight: { request, isSeen in
                    if isSeen { outOfSight.remove(request) } else { outOfSight.insert(request) }
                },
                shortcuts: shortcuts))
            .onChange(of: shown, initial: true) { shownTask = $1 }
            .onChange(of: page, initial: true) { ring.show($1) }
            .onAppear { ring.show(page) }
            .visitTask(id: id) { ring.show(self.page) }
            .onDisappear { ring.leave(id) }
    }
}

private struct TellsIfInSight: ViewModifier {
    var requests: [String]
    @Environment(\.approvalKeys) private var keys

    func body(content: Content) -> some View {
        content.onScrollVisibilityChange(threshold: 0.1) { isSeen in requests.forEach { keys.isInSight($0, isSeen) } }
    }
}
