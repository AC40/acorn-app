import SwiftUI

@MainActor
@Observable
final class SuggestedMessage {
    static let key = "suggestNextMessage"
    static let maxAge: TimeInterval = 30 * 60

    private static let pauseBeforePaidRequest: Duration = .seconds(0.8)

    private enum Known { case dismissed, suggested(MessageSuggestion) }

    private var suggestion: MessageSuggestion?
    @ObservationIgnored private static var known: [String: Known] = [:]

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

    func dismiss() {
        guard let id = suggestion?.itemId else { return }
        suggestion = nil
        Self.known[id] = .dismissed
    }

    func requestPaidSuggestion(_ answer: Item, thread: ThreadStore, store: AcornStore, isWanted: () -> Bool) async {
        switch Self.known[answer.id] {
        case .dismissed: suggestion = nil; return
        case .suggested(let s): suggestion = s; return
        case nil: break
        }
        guard answer.createdAt.timeIntervalSinceNow > -Self.maxAge else { return }
        try? await Task.sleep(for: Self.pauseBeforePaidRequest)
        guard !Task.isCancelled, isWanted() else { return }
        guard let s = try? await store.api.suggestion(thread: thread.threadId) else { return }
        Self.known[s.itemId] = .suggested(s)
        suggestion = s
    }
}
