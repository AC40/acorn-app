import SwiftUI

/// The keys for yes and no belong to one request of a page at a time. SwiftUI
/// gives a key that several buttons share to the first of them, whichever
/// request the user reads.
struct ApprovalKeys {
    var holder: String?
    var reading: Binding<String?> = .constant(nil)
    var shortcuts = CustomShortcuts()

    func shortcut(_ action: AppAction, for id: String) -> KeyboardShortcut? {
        holder == id ? shortcuts.combo(for: action)?.keyboardShortcut : nil
    }

    func hint(_ text: String, _ action: AppAction, for id: String) -> String {
        holder == id ? shortcuts.hint(text, for: action) : text
    }

    static func holder(of waiting: [ApprovalRequest], reading: String?) -> String? {
        let ids = ApprovalGroup.groups(waiting).flatMap(\.requests).filter { $0.isPermission && $0.state == .pending }.map(\.id)
        return ids.first { $0 == reading } ?? ids.first
    }
}

extension EnvironmentValues {
    @Entry var approvalKeys = ApprovalKeys()
}

extension View {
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
