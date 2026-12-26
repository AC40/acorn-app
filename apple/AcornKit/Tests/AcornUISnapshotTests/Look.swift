import AcornBlob
import SwiftUI
@testable import AcornUI

/// The theme and the text size that something is drawn with. The app keeps
/// both in values of the whole process, and every color and font reads them.
struct Look {
    var theme = AcornTheme.acorn
    var scale: CGFloat = 1

    /// Runs with this look, and nobody else with another one meanwhile: suites
    /// run side by side, and each pause of one is time for the others. The
    /// settings are those that a window of the app follows (`acornThemed`).
    func hold<T>(_ work: @MainActor (UserDefaults) async throws -> T) async rethrows -> T {
        await Self.enter()
        let before = (AcornTheme.current, TextScale.current)
        let suite = "acorn.look.\(ProcessInfo.processInfo.processIdentifier)"
        let settings = UserDefaults(suiteName: suite)!
        (AcornTheme.current, TextScale.current) = (theme, scale)
        settings.set(theme.rawValue, forKey: AcornTheme.key)
        settings.set(Int(scale * 100), forKey: TextScale.key)
        defer {
            (AcornTheme.current, TextScale.current) = before
            settings.removePersistentDomain(forName: suite)
            Self.leave()
        }
        return try await work(settings)
    }

    private static var isHeld = false
    private static var waiting: [CheckedContinuation<Void, Never>] = []

    private static func enter() async {
        guard isHeld else { isHeld = true; return }
        await withCheckedContinuation { waiting.append($0) }
    }

    private static func leave() {
        if waiting.isEmpty { isHeld = false } else { waiting.removeFirst().resume() }
    }
}
