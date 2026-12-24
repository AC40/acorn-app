import SwiftUI

/// The next message the bot's last answer suggests. It is asked for only
/// when the answer is done, the thread is open and the field is empty; the
/// server makes it with a small model and keeps one per answer.
@MainActor
@Observable
final class SuggestedMessage {
    /// Key for `@AppStorage`: shown at all (on until turned off).
    static let key = "suggestNextMessage"
    /// Older answers get none: the talk has moved on.
    static let maxAge: TimeInterval = 30 * 60

    private var suggestion: MessageSuggestion?
    /// Kept while the app runs, so going back to a bot does not ask again.
    @ObservationIgnored private static var known: [String: MessageSuggestion] = [:]

    /// The answer that could get a suggestion: the last word in the thread.
    static func answer(in thread: ThreadStore) -> Item? {
        for item in thread.items.reversed() {
            switch item.kind {
            case .assistantMessage: return item.status == .done && !(item.text ?? "").isEmpty ? item : nil
            case .turnSummary, .files, .page, .meeting: continue
            default: return nil
            }
        }
        return nil
    }

    func text(for answerId: String?) -> String? {
        guard let s = suggestion, s.itemId == answerId, !s.text.isEmpty else { return nil }
        return s.text
    }

    /// The user does not want this one.
    func dismiss() {
        guard let id = suggestion?.itemId else { return }
        suggestion = nil
        Self.known[id] = MessageSuggestion(itemId: id, text: "")
    }

    func ask(_ answer: Item, thread: ThreadStore, store: AcornStore, isWanted: () -> Bool) async {
        if let known = Self.known[answer.id] { suggestion = known; return }
        guard answer.createdAt.timeIntervalSinceNow > -Self.maxAge else { return }
        // Someone who types right away, or only looks in, costs nothing.
        try? await Task.sleep(for: .seconds(0.8))
        guard !Task.isCancelled, isWanted() else { return }
        // No suggestion is no error: the field just stays as it is.
        guard let s = try? await store.api.suggestion(thread: thread.threadId) else { return }
        Self.known[s.itemId] = s
        suggestion = s
    }
}
