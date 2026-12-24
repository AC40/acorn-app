import SwiftUI

/// Saves the changes of a settings page one after the other, so that an
/// older answer never comes after a newer one. Only the newest waiting
/// change is sent.
@MainActor @Observable
final class Autosaver {
    private(set) var isSaving = false
    /// Something was saved since the page opened.
    private(set) var hasSaved = false
    private(set) var error: AcornError?
    @ObservationIgnored private var next: (@MainActor () async throws -> Void)?

    /// `onError` is for a page that is gone and can't show the error itself.
    func save(onError: ((Error) -> Void)? = nil, _ change: @escaping @MainActor () async throws -> Void) {
        next = change
        guard !isSaving else { return }
        isSaving = true
        Task {
            while let change = next {
                next = nil
                do {
                    try await change()
                    error = nil
                    hasSaved = true
                } catch {
                    self.error = AcornError.from(error)
                    onError?(error)
                }
            }
            isSaving = false
        }
    }
}

extension View {
    /// Saves a while after the last change, and at once when the page closes
    /// or the app goes to the background. `save` must do nothing when there
    /// is nothing to save. Its argument says whether the page is closing.
    func autosaves<Value: Equatable>(_ value: Value, after pause: Duration = .seconds(0.8), save: @escaping (_ closing: Bool) -> Void) -> some View {
        modifier(Autosaves(value: value, pause: pause, save: save))
    }
}

private struct Autosaves<Value: Equatable>: ViewModifier {
    var value: Value
    var pause: Duration
    var save: (Bool) -> Void
    @Environment(\.scenePhase) private var phase

    func body(content: Content) -> some View {
        content
            .onChange(of: value) { _, _ in changes += 1 }
            .task(id: changes) {
                guard changes > 0, (try? await Task.sleep(for: pause)) != nil else { return }
                save(false)
            }
            .onChange(of: phase) { _, now in if now != .active { save(false) } }
            .onDisappear { save(true) }
    }

    @State private var changes = 0
}

extension String {
    /// Without the spaces and line ends around it: what the server keeps.
    var trimmed: String { trimmingCharacters(in: .whitespacesAndNewlines) }

    /// Takes over a value that changed elsewhere, but only when this one has
    /// no edit since `old`. A space the user just typed is not removed.
    mutating func follow(_ now: String, from old: String) {
        if trimmed == old.trimmed, trimmed != now.trimmed { self = now }
    }
}
