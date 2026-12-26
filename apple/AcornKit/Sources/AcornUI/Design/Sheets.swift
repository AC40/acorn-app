import AcornKit
import SwiftUI

/// The confirm button of a sheet.
struct SheetConfirm {
    var title: String
    var disabled: Bool
    var action: () -> Void

    init(_ title: String, disabled: Bool = false, action: @escaping () -> Void) {
        self.title = title
        self.disabled = disabled
        self.action = action
    }
}

/// Saves what a sheet holds. The sheet stays open until it is saved, and
/// shows why it was not: what the user wrote is not lost.
@MainActor @Observable
final class SheetSaver {
    private(set) var isSaving = false
    private(set) var error: AcornError?

    func save(then done: @escaping () -> Void, _ work: @escaping @MainActor () async throws -> Void) {
        guard !isSaving else { return }
        isSaving = true
        error = nil
        Task {
            do {
                try await work()
                done()
            } catch { self.error = AcornError.from(error) }
            isSaving = false
        }
    }
}

/// The frame of an editor sheet.
///
/// On iPhone and iPad it is a navigation stack with Cancel and Save in the
/// bar. On the Mac a navigation stack in a sheet draws tinted title and
/// button bars that do not match the app, so there it is a plain panel: a
/// title, the content, and the buttons in a footer.
struct SheetScaffold<Content: View>: View {
    var title: String
    var size: CGSize
    var cancelTitle: String?
    var onCancel: (() -> Void)?
    var cancelDisabled: Bool
    var confirm: SheetConfirm?
    var content: Content
    @Environment(\.dismiss) private var dismiss

    init(_ title: String, size: CGSize = CGSize(width: 520, height: 560), cancelTitle: String? = String(localized: "Cancel"),
                onCancel: (() -> Void)? = nil, cancelDisabled: Bool = false, confirm: SheetConfirm? = nil, @ViewBuilder content: () -> Content) {
        self.title = title
        self.size = size
        self.cancelTitle = cancelTitle
        self.onCancel = onCancel
        self.cancelDisabled = cancelDisabled
        self.confirm = confirm
        self.content = content()
    }

    private func cancel() {
        guard !cancelDisabled else { return } // esc comes here, too
        if let onCancel { onCancel() } else { dismiss() }
    }

    var body: some View {
        #if os(macOS)
        VStack(spacing: 0) {
            HStack {
                Text(title).font(.acornTitle).foregroundStyle(AcornColor.ink).lineLimit(1)
                Spacer()
            }
            .padding(.horizontal, 24).padding(.top, 20).padding(.bottom, 14)
            Divider()
            content
                .scrollContentBackground(.hidden)
                .frame(maxWidth: .infinity, maxHeight: .infinity)
            Divider()
            HStack(spacing: 10) {
                Spacer()
                if let cancelTitle {
                    Button(cancelTitle, action: cancel).buttonStyle(.acornSecondary(small: true)).keyboardShortcut(.cancelAction).disabled(cancelDisabled)
                }
                if let confirm {
                    Button(confirm.title, action: confirm.action).buttonStyle(.acornPrimary(small: true))
                        .keyboardShortcut(.defaultAction).disabled(confirm.disabled)
                }
            }
            .padding(.horizontal, 24).padding(.vertical, 14)
        }
        .background(AcornColor.canvas)
        // Smaller in a small window, or it would hang out of it.
        .macSheetFrame(width: size.width, height: size.height, minWidth: min(size.width, 480), minHeight: min(size.height, 360))
        .onExitCommand(perform: cancel)
        #else
        NavigationStack {
            content
                .scrollContentBackground(.hidden)
                .modifier(SheetGround())
                .navigationTitle(title)
                .navigationBarTitleDisplayMode(.inline)
                .toolbar {
                    if let cancelTitle {
                        ToolbarItem(placement: .cancellationAction) { Button(cancelTitle, action: cancel).disabled(cancelDisabled) }
                    }
                    if let confirm {
                        ToolbarItem(placement: .confirmationAction) { Button(confirm.title, action: confirm.action).disabled(confirm.disabled) }
                    }
                }
        }
        #endif
    }
}

/// The frame of a sheet with something to look at, and room for it: a title
/// with a line under it, what can be done with it, and Done.
struct ViewerSheet<Action: View, Content: View>: View {
    var title: String
    var note: String
    /// On the Mac.
    var size: CGSize
    @ViewBuilder var action: Action
    @ViewBuilder var content: Content
    @Environment(\.dismiss) private var dismiss

    var body: some View {
        #if os(macOS)
        VStack(spacing: 0) {
            HStack(spacing: 10) {
                VStack(alignment: .leading, spacing: 1) {
                    Text(title).font(.acornTitle).foregroundStyle(AcornColor.ink)
                    Text(note).font(.acornCaption).foregroundStyle(AcornColor.inkTertiary)
                }
                Spacer()
                action
                Button("Done") { dismiss() }.buttonStyle(.acornSecondary(small: true)).keyboardShortcut(.cancelAction)
            }
            .padding(.horizontal, 20).padding(.vertical, 14)
            Divider()
            content
        }
        .background(AcornColor.canvas)
        .macSheetFrame(width: size.width, height: size.height, minWidth: 560, minHeight: 360)
        #else
        NavigationStack {
            content
                .background(AcornColor.canvas)
                .navigationTitle(title)
                .navigationSubtitle(note)
                .navigationBarTitleDisplayMode(.inline)
                .toolbar {
                    ToolbarItem(placement: .cancellationAction) { Button("Done") { dismiss() } }
                    if Action.self != EmptyView.self { ToolbarItem(placement: .primaryAction) { action } }
                }
        }
        #endif
    }
}
