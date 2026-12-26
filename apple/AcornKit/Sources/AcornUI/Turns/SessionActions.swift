import SwiftUI

// What the user can do with the session behind a bot's chat. The menus, the
// keys, the slash commands and the inspector all end up here.

extension AppModel {
    /// Makes room in the session now: the bot writes a summary and goes on from it.
    func compactSession(_ bot: Bot) {
        session(bot, nothing: String(localized: "There is nothing to compact yet")) {
            if try await $0.api.compactSession(bot: bot.id) { self.say(String(localized: "Compacts after this turn"), "arrow.down.right.and.arrow.up.left") }
        }
    }

    /// The same bot with an empty session. At once: the divider in the
    /// thread has the undo.
    func freshSession(_ bot: Bot) {
        session(bot, nothing: String(localized: "The session is empty already")) {
            if try await $0.api.freshSession(bot: bot.id) { self.say(String(localized: "Starts fresh after this turn"), "sparkles") }
        }
    }

    func undoFreshSession(_ botId: String) {
        guard let bot = store?.bot(botId) else { return }
        session(bot, nothing: String(localized: "Too late to undo: something was said since")) { try await $0.api.undoFreshSession(bot: botId) }
    }

    /// Opens the side question of a bot, beside its chat.
    func askSide(_ bot: Bot) {
        #if os(macOS)
        if selection != .bot(bot.id) { selection = .bot(bot.id) }
        #endif
        panel = .side(bot.id)
    }

    /// Sends a question on the side and shows it (`/side why…`).
    func askSide(_ bot: Bot, _ question: String) {
        askSide(bot)
        guard let store, !question.isEmpty else { return }
        let thread = store.thread(for: store.side(of: bot.id))
        do { try thread.post(MessageDraft(text: question)) } catch { store.report(error) }
    }

    /// Puts a side question and its answer into the chat, and goes there.
    func moveSide(_ side: SideChat) {
        guard let store else { return }
        Task {
            do {
                let moved = try await store.moveSide(side)
                if panel == .side(side.botId) { panel = nil }
                Haptics.success()
                jumpTarget = JumpTarget(botId: side.botId, itemId: moved.itemId, seq: moved.seq)
            } catch { store.report(error) }
        }
    }

    private func session(_ bot: Bot, nothing: String, _ call: @escaping @MainActor (AcornStore) async throws -> Void) {
        guard let store else { return }
        Task {
            do {
                try await store.acrossRestart(waits: { say(String(localized: "Reconnecting"), "arrow.clockwise") }) { try await call(store) }
            } catch {
                let e = AcornError.from(error)
                if e.status == 409 { say(nothing, "info.circle") } else { store.report(error) }
            }
        }
    }

    private func say(_ text: String, _ symbol: String) { notice = Notice(text: text, symbol: symbol) }
}
