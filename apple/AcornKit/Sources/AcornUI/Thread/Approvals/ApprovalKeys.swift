import SwiftUI

/// The keys for yes and no belong to one request of a page at a time. SwiftUI
/// gives a key that several buttons share to the first of them, whichever
/// request the user reads.
struct ApprovalKeys {
    /// The request the keys act on.
    var holder: String?
    /// The request the user is at: the open row of a stack, or a card with a
    /// changed email or an open panel.
    var reading: Binding<String?> = .constant(nil)
    var shortcuts = CustomShortcuts()

    func shortcut(_ action: AppAction, for id: String) -> KeyboardShortcut? {
        holder == id ? shortcuts.combo(for: action)?.keyboardShortcut : nil
    }

    /// The tooltip of a button, with its key while it has one.
    func hint(_ text: String, _ action: AppAction, for id: String) -> String {
        holder == id ? shortcuts.hint(text, for: action) : text
    }

    /// The request the user is at, else the first one of the page.
    static func holder(of waiting: [ApprovalRequest], reading: String?) -> String? {
        let ids = ApprovalGroup.groups(waiting).flatMap(\.requests).filter { $0.isPermission && $0.state == .pending }.map(\.id)
        return ids.first { $0 == reading } ?? ids.first
    }
}

extension EnvironmentValues {
    /// Without a page that gives them out, no card has keys.
    @Entry var approvalKeys = ApprovalKeys()
}

extension View {
    /// Gives the approval keys to one of the requests on this page.
    /// - waiting: in the order they are shown.
    func approvalKeys(for waiting: [ApprovalRequest]) -> some View { modifier(ApprovalKeysOnPage(waiting: waiting)) }
}

private struct ApprovalKeysOnPage: ViewModifier {
    var waiting: [ApprovalRequest]
    @AppStorage(CustomShortcuts.key) private var shortcuts = CustomShortcuts()
    @State private var reading: String?

    func body(content: Content) -> some View {
        content.environment(\.approvalKeys, ApprovalKeys(holder: ApprovalKeys.holder(of: waiting, reading: reading), reading: $reading, shortcuts: shortcuts))
    }
}
