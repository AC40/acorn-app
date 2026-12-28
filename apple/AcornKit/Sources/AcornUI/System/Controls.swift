import AcornKit
import SwiftUI

public enum ControlRequest: Hashable, Sendable {
    case talk(bot: String)
    case ask(bot: String)
    case record
}

struct ComposerStart: Hashable {
    enum Kind { case write, call }
    var chat: String
    var kind: Kind
}

extension AppModel {
    public func take(_ request: ControlRequest) async {
        if let lock = system?.lock, !(await lock.waitUntilUnlocked()) { return }
        guard let store else { return }
        switch request {
        case .talk(let id): await start(.call, bot: id, store)
        case .ask(let id): await start(.write, bot: id, store)
        case .record:
            uncover()
            if recordings.isRecording { return }
            guard store.has(.meetings) else { return say(String(localized: "Meetings are turned off in Settings › Features"), "waveform.slash") }
            guard perform(.recordCall) else { return say(String(localized: "Acorn can't record on this device"), "mic.slash") }
        }
    }

    private func start(_ kind: ComposerStart.Kind, bot id: String, _ store: AcornStore) async {
        uncover()
        let found: Bot?
        do { found = try await id.isEmpty ? lastActiveBot(store) : bot(id, store) } catch { return store.report(error) }
        guard let bot = found else {
            return id.isEmpty ? () : say(String(localized: "This bot is gone. Choose another one in the control."), "questionmark.circle")
        }
        guard kind == .write || store.has(.voice) else { return say(String(localized: "Voice is turned off in Settings › Features"), "waveform.slash") }
        botSettings = nil
        open(bot: bot.id)
        composerStart = ComposerStart(chat: bot.id, kind: kind)
    }

    private func bot(_ id: String, _ store: AcornStore) async throws -> Bot? {
        if let bot = store.bot(id) { return bot }
        do {
            let bot = try await store.api.bot(id)
            store.apply(.botUpdated(bot))
            return bot
        } catch let e as AcornError where e.status == 404 { return nil }
    }

    private func lastActiveBot(_ store: AcornStore) async -> Bot? {
        if !store.hasLoaded { await store.refreshAll() }
        return store.bots.first { !store.chatList.place($0.id).hidden }
    }

    private func say(_ text: String, _ symbol: String) { notice = Notice(text: text, symbol: symbol) }
}
