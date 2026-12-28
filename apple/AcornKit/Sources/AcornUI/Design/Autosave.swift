import SwiftUI

@MainActor @Observable
final class Autosaver {
    private(set) var isSaving = false
    private(set) var hasSaved = false
    private(set) var error: AcornError?
    @ObservationIgnored private var next: (change: @MainActor () async throws -> Void, onError: ((Error) -> Void)?)?

    func save(onError: ((Error) -> Void)? = nil, _ change: @escaping @MainActor () async throws -> Void) {
        next = (change, onError)
        guard !isSaving else { return }
        isSaving = true
        Task {
            while let (change, onError) = next {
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
    func autosaves<Value: Equatable>(_ value: Value, after pause: Duration = .seconds(0.8), saveIfChanged: @escaping (_ closing: Bool) -> Void) -> some View {
        modifier(Autosaves(value: value, pause: pause, saveIfChanged: saveIfChanged))
    }
}

private struct Autosaves<Value: Equatable>: ViewModifier {
    var value: Value
    var pause: Duration
    var saveIfChanged: (Bool) -> Void
    @Environment(\.scenePhase) private var phase

    func body(content: Content) -> some View {
        content
            .onChange(of: value) { _, _ in changes += 1 }
            .task(id: changes) {
                guard changes > 0, (try? await Task.sleep(for: pause)) != nil else { return }
                saveIfChanged(false)
            }
            .onChange(of: phase) { _, now in if now != .active { saveIfChanged(false) } }
            .onDisappear { saveIfChanged(true) }
    }

    @State private var changes = 0
}

struct SavedText {
    var text = ""
    private var stored = ""

    init() {}

    mutating func load(_ value: String, isEditing: Bool) {
        if isEditing { text.follow(value, from: stored) } else { text = value }
        stored = value
    }

    var change: String? { text.trimmed == stored.trimmed ? nil : text.trimmed }
}

extension String {
    var trimmed: String { trimmingCharacters(in: .whitespacesAndNewlines) }

    var nonEmpty: String? { isEmpty ? nil : self }

    mutating func follow(_ now: String, from old: String) {
        if trimmed == old.trimmed, trimmed != now.trimmed { self = now }
    }
}
