import AcornBlob
import SwiftUI
@testable import AcornUI

struct Look {
    var theme = AcornTheme.acorn
    var scale: CGFloat = 1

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
