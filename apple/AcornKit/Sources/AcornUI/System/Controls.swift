import AcornKit
import SwiftUI

/// What a control in Control Center, on the Lock Screen or on the Action
/// button asks of the app. It is no `acorn://` link: any web page can open
/// one of those, and none may start a call.
public enum ControlRequest: Hashable, Sendable {
    case talk(bot: String)
    case ask(bot: String)
    case record
}

/// What a message field does once its chat is on screen.
struct ComposerStart: Hashable {
    enum Kind { case write, call }
    var chat: String
    var kind: Kind
}

extension AppModel {
    /// Goes to the right place. The app may have started just for this, and
    /// may be locked: nothing happens before it was unlocked.
    public func take(_ request: ControlRequest) async {
        if let lock = system?.lock, !(await lock.waitUntilUnlocked()) { return }
        guard let store else { return } // the first setup is on screen
        switch request {
        case .talk(let id): await start(.call, bot: id, store)
        case .ask(let id): await start(.write, bot: id, store)
        case .record:
            uncover()
            // A second press must not end the recording.
            if recordings.isRecording { return }
            guard store.has(.meetings) else { return say(String(localized: "Meetings are turned off in Settings › Overview"), "waveform.slash") }
            guard perform(.recordCall) else { return say(String(localized: "Acorn can't record on this device"), "mic.slash") }
        }
    }

    private func start(_ kind: ComposerStart.Kind, bot id: String, _ store: AcornStore) async {
        uncover()
        let found: Bot?
        do { found = try await id.isEmpty ? lastActiveBot(store) : bot(id, store) } catch { return store.report(error) }
        guard let bot = found else {
            // Without any bot the app only opens.
            return id.isEmpty ? () : say(String(localized: "This bot is gone. Choose another one in the control."), "questionmark.circle")
        }
        guard kind == .write || store.has(.voice) else { return say(String(localized: "Voice is turned off in Settings › Overview"), "waveform.slash") }
        botSettings = nil // saves by itself
        open(bot: bot.id)
        composerStart = ComposerStart(chat: bot.id, kind: kind)
    }

    /// Nil when the server says that it is gone. The list may be the saved one
    /// of the last time, without a bot that was made on another device.
    private func bot(_ id: String, _ store: AcornStore) async throws -> Bot? {
        if let bot = store.bot(id) { return bot }
        do {
            let bot = try await store.api.bot(id)
            store.apply(.botUpdated(bot))
            return bot
        } catch let e as AcornError where e.status == 404 { return nil }
    }

    /// For a control without a chosen bot, and for one that must not say which
    /// it is because the lock hides names.
    private func lastActiveBot(_ store: AcornStore) async -> Bot? {
        if !store.hasLoaded { await store.refreshAll() }
        return store.bots.first { !store.chatList.place($0.id).hidden }
    }

    private func say(_ text: String, _ symbol: String) { notice = Notice(text: text, symbol: symbol) }
}
