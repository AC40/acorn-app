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
        for _ in 0..<50 where !store.hasLoaded { try? await Task.sleep(for: .milliseconds(200)) }
        switch request {
        case .talk(let id): start(.call, bot: id, store)
        case .ask(let id): start(.write, bot: id, store)
        case .record:
            uncover()
            // A second press must not end the recording.
            if recordings.isRecording { return }
            guard store.has(.meetings) else { return say(String(localized: "Meetings are turned off in Settings › Overview"), "waveform.slash") }
            guard perform(.recordCall) else { return say(String(localized: "Acorn can't record on this device"), "mic.slash") }
        }
    }

    private func start(_ kind: ComposerStart.Kind, bot id: String, _ store: AcornStore) {
        guard let bot = store.bot(id) else {
            uncover()
            // Without a chosen bot (no bot was there yet) the app only opens.
            return id.isEmpty ? () : say(String(localized: "This bot is gone. Choose another one in the control."), "questionmark.circle")
        }
        guard kind == .write || store.has(.voice) else { return say(String(localized: "Voice is turned off in Settings › Overview"), "waveform.slash") }
        botSettings = nil // saves by itself
        open(bot: bot.id)
        composerStart = ComposerStart(chat: bot.id, kind: kind)
    }

    private func say(_ text: String, _ symbol: String) { notice = Notice(text: text, symbol: symbol) }
}
