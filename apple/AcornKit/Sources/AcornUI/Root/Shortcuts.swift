import SwiftUI
#if os(macOS)
import AppKit
#endif

// MARK: - Keys

/// A key with its modifier keys, independent of AppKit so that the list of
/// shortcuts can be checked in tests.
public struct KeyCombo: Hashable, Sendable, Codable {
    public struct Mods: OptionSet, Hashable, Sendable, Codable {
        public let rawValue: Int
        public init(rawValue: Int) { self.rawValue = rawValue }
        public static let control = Mods(rawValue: 1)
        public static let option = Mods(rawValue: 2)
        public static let shift = Mods(rawValue: 4)
        public static let command = Mods(rawValue: 8)
    }

    /// A character in lower case, or "up", "down", "left", "right", "tab",
    /// "return", "delete", "space".
    public var key: String
    public var mods: Mods

    public init(_ key: String, _ mods: Mods) {
        self.key = key
        self.mods = mods
    }

    /// As the menus write it: ⌃⌥⇧⌘ and the key.
    public var display: String {
        var s = ""
        if mods.contains(.control) { s += "⌃" }
        if mods.contains(.option) { s += "⌥" }
        if mods.contains(.shift) { s += "⇧" }
        if mods.contains(.command) { s += "⌘" }
        switch key {
        case "up": s += "↑"
        case "down": s += "↓"
        case "left": s += "←"
        case "right": s += "→"
        case "tab": s += "⇥"
        case "return": s += "↩"
        case "delete": s += "⌫"
        case "space": s += "Space"
        case "=": s += "+"   // the key that carries + on a US keyboard, as in ⌘+ for zoom
        case "-": s += "−"
        default: s += key.uppercased()
        }
        return s
    }

    public var keyEquivalent: KeyEquivalent {
        switch key {
        case "up": .upArrow
        case "down": .downArrow
        case "left": .leftArrow
        case "right": .rightArrow
        case "tab": .tab
        case "return": .return
        case "delete": .delete
        case "space": .space
        default: KeyEquivalent(key.first ?? " ")
        }
    }

    public var keyboardShortcut: KeyboardShortcut {
        KeyboardShortcut(keyEquivalent, modifiers: eventModifiers)
    }

    public var eventModifiers: EventModifiers {
        var m: EventModifiers = []
        if mods.contains(.control) { m.insert(.control) }
        if mods.contains(.option) { m.insert(.option) }
        if mods.contains(.shift) { m.insert(.shift) }
        if mods.contains(.command) { m.insert(.command) }
        return m
    }
}

// MARK: - Actions

/// Everything the Mac app does from the keyboard. This one list drives the
/// key handler, the menus, the command palette and the shortcut sheet.
public enum AppAction: String, CaseIterable, Identifiable, Sendable {
    case palette, searchMessages, inbox, routines, meetings, tasks, files, pages, skills, usage, connections, secrets, settings, addMail
    case joinCall, recordCall
    case nextBot, previousBot, nextUnread, back, forward
    case pinChat, markUnread, muteChat, hideChat, renameChat, duplicateBot, openWindow
    case newBot, newGroup, quickMessage, focusMessage, attach, captureWindow, captureArea, voice, dictate, brain, moreEffort, lessEffort, copyAnswer, readAloud, botSettings, memory, openWork, stop
    case sideQuestion, compact, freshSession
    case find, findNext, findPrevious, previousQuestion, nextQuestion, reply
    case editQueued, steerQueued, sendQueuedNow
    case approve, allowAlways, deny, denyWithNote
    case sidebar, unreadOnly, details, toolCalls, theme, textLarger, textSmaller, textNormal, reconnect, lock, shortcuts, feedback

    public var id: String { rawValue }

    /// The part of Acorn it belongs to: with that turned off, the action is
    /// not in the menus and its keys do nothing.
    var feature: Feature? {
        switch self {
        case .routines: .routines
        case .meetings, .joinCall, .recordCall: .meetings
        case .tasks: .tasks
        case .pages: .pages
        case .skills: .skills
        case .voice, .dictate, .readAloud: .voice
        default: nil
        }
    }

    public var title: String {
        switch self {
        case .palette: "Command Palette…"
        case .searchMessages: "Search All Messages…"
        case .find: "Find…"
        case .findNext: "Find Next"
        case .findPrevious: "Find Previous"
        case .previousQuestion: "Previous Question"
        case .nextQuestion: "Next Question"
        case .reply: "Reply to Last Message"
        case .editQueued: "Edit Last Queued Message"
        case .steerQueued: "Steer With Next Queued Message"
        case .sendQueuedNow: "Send Next Queued Message Now"
        case .inbox: "Inbox"
        case .routines: "Routines"
        case .meetings: "Meetings"
        case .joinCall: "Send a Bot to a Call…"
        case .recordCall: "Record a Call or Talk…"
        case .tasks: "Tasks"
        case .files: "Files"
        case .pages: "Pages"
        case .skills: "Skills"
        case .usage: "Usage"
        case .connections: "Connections"
        case .secrets: "Secrets"
        case .settings: "Settings…"
        case .addMail: "Add Mail Account…"
        case .nextBot: "Next Bot"
        case .previousBot: "Previous Bot"
        case .nextUnread: "Next Bot That Needs You"
        case .back: "Back"
        case .forward: "Forward"
        case .pinChat: "Pin or Unpin"
        case .markUnread: "Mark as Read or Unread"
        case .muteChat: "Mute or Unmute"
        case .hideChat: "Hide or Show in List"
        case .renameChat: "Rename"
        case .duplicateBot: "Duplicate…"
        case .openWindow: "Open in New Window"
        case .unreadOnly: "Show Unread Only"
        case .newBot: "New Bot…"
        case .newGroup: "New Group…"
        case .quickMessage: "Quick Message…"
        case .focusMessage: "Write a Message"
        case .attach: "Attach Files…"
        case .captureWindow: "Capture a Window…"
        case .captureArea: "Capture Part of the Screen…"
        case .voice: "Voice Mode"
        case .dictate: "Dictate Message"
        case .readAloud: "Read Last Answer Aloud"
        case .brain: "Change Brain…"
        case .moreEffort: "More Effort"
        case .lessEffort: "Less Effort"
        case .copyAnswer: "Copy Last Answer"
        case .botSettings: "Bot Settings…"
        case .memory: "Memory…"
        case .openWork: "Open Work…"
        case .stop: "Stop"
        case .sideQuestion: "Ask on the Side…"
        case .compact: "Compact Session"
        case .freshSession: "Start Fresh Session"
        case .approve: "Allow Once"
        case .allowAlways: "Always Allow"
        case .deny: "Deny"
        case .denyWithNote: "Deny and Say Why"
        case .sidebar: "Show or Hide Sidebar"
        case .details: "Show or Hide Details"
        case .toolCalls: "Next Tool Call Style"
        case .theme: "Next Theme"
        case .textLarger: "Larger Text"
        case .textSmaller: "Smaller Text"
        case .textNormal: "Normal Text Size"
        case .reconnect: "Reconnect"
        case .lock: "Lock Acorn"
        case .shortcuts: "Keyboard Shortcuts"
        case .feedback: "Send Feedback…"
        }
    }

    /// The key the action has until the user picks another one.
    public var defaultCombo: KeyCombo {
        switch self {
        case .palette: KeyCombo("k", .command)
        case .searchMessages: KeyCombo("f", [.command, .option])
        case .find: KeyCombo("f", .command)
        case .findNext: KeyCombo("g", .command)
        case .findPrevious: KeyCombo("g", [.command, .shift])
        case .previousQuestion: KeyCombo("up", [.command, .control])
        case .nextQuestion: KeyCombo("down", [.command, .control])
        case .reply: KeyCombo("r", [.command, .option])
        case .editQueued: KeyCombo("e", [.command, .option])
        case .steerQueued: KeyCombo("return", [.command, .control])
        case .sendQueuedNow: KeyCombo("return", [.command, .shift])
        case .inbox: KeyCombo("i", [.command, .shift])
        case .routines: KeyCombo("r", [.command, .shift])
        case .meetings: KeyCombo("j", [.command, .option])
        case .joinCall: KeyCombo("j", [.command, .shift])
        case .recordCall: KeyCombo("r", [.command, .control])
        case .tasks: KeyCombo("t", [.command, .option])
        case .files: KeyCombo("f", [.command, .shift])
        case .pages: KeyCombo("p", [.command, .option])
        case .skills: KeyCombo("s", [.command, .shift])
        case .usage: KeyCombo("u", [.command, .option])
        case .settings: KeyCombo(",", .command)
        case .addMail: KeyCombo("a", [.command, .control])
        case .connections: KeyCombo("o", [.command, .shift])
        case .secrets: KeyCombo("k", [.command, .shift])
        case .nextBot: KeyCombo("down", [.command, .option])
        case .previousBot: KeyCombo("up", [.command, .option])
        case .nextUnread: KeyCombo("u", [.command, .shift])
        case .back: KeyCombo("[", .command)
        case .forward: KeyCombo("]", .command)
        case .pinChat: KeyCombo("p", [.command, .control])
        case .markUnread: KeyCombo("u", [.command, .control])
        case .muteChat: KeyCombo("m", [.command, .control])
        case .hideChat: KeyCombo("h", [.command, .control])
        case .renameChat: KeyCombo("e", [.command, .control])
        case .duplicateBot: KeyCombo("d", .command)
        case .openWindow: KeyCombo("o", [.command, .control])
        case .unreadOnly: KeyCombo("l", [.command, .control])
        case .newBot: KeyCombo("n", .command)
        case .newGroup: KeyCombo("n", [.command, .shift])
        case .quickMessage: KeyCombo("j", .command)
        case .focusMessage: KeyCombo("l", .command)
        case .attach: KeyCombo("a", [.command, .shift])
        // As ⇧⌘4 and ⇧⌘5 of macOS, with the picture in the draft.
        case .captureArea: KeyCombo("4", [.command, .option])
        case .captureWindow: KeyCombo("5", [.command, .option])
        case .voice: KeyCombo("m", [.command, .shift])
        case .dictate: KeyCombo("d", [.command, .shift])
        case .readAloud: KeyCombo("l", [.command, .option])
        case .brain: KeyCombo("b", [.command, .shift])
        case .moreEffort: KeyCombo("=", [.command, .option])
        case .lessEffort: KeyCombo("-", [.command, .option])
        case .copyAnswer: KeyCombo("c", [.command, .shift])
        // ⌥⌘, and not ⇧⌘,: with Shift the key is "<" or ";" on many layouts,
        // and the press then lands on Settings… (⌘,).
        case .botSettings: KeyCombo(",", [.command, .option])
        case .memory: KeyCombo("e", [.command, .shift])
        case .openWork: KeyCombo("o", [.command, .option])
        case .stop: KeyCombo(".", .command)
        case .sideQuestion: KeyCombo("s", [.command, .option])
        case .compact: KeyCombo("k", [.command, .option])
        case .freshSession: KeyCombo("n", [.command, .option])
        case .approve: KeyCombo("return", .command)
        case .allowAlways: KeyCombo("return", [.command, .option])
        case .deny: KeyCombo("delete", .command)
        case .denyWithNote: KeyCombo("delete", [.command, .shift])
        case .sidebar: KeyCombo("s", [.command, .control])
        case .details: KeyCombo("i", [.command, .option])
        case .toolCalls: KeyCombo("t", [.command, .shift])
        case .theme: KeyCombo("t", [.command, .control])
        case .textLarger: KeyCombo("=", .command)
        case .textSmaller: KeyCombo("-", .command)
        case .textNormal: KeyCombo("0", .command)
        case .reconnect: KeyCombo("r", .command)
        case .lock: KeyCombo("l", [.command, .shift])
        case .shortcuts: KeyCombo("/", .command)
        case .feedback: KeyCombo("b", [.command, .option])
        }
    }

    /// The key the action has now: the user's choice, else the default.
    /// Nil when the user removed the key.
    public var combo: KeyCombo? { CustomShortcuts.stored.combo(for: self) }

    /// A tooltip with the action's key, as in "Stop (⌘.)"; without one when
    /// the user removed the key.
    public func hint(_ text: String) -> String {
        combo.map { "\(text) (\($0.display))" } ?? text
    }

    /// Other keys for the same action: tab keys for the bots as in a browser,
    /// and the keys that carry + and / on keyboards where they need Shift or
    /// sit on a key of their own (German and others).
    public var alternates: [KeyCombo] {
        switch self {
        case .nextBot: [KeyCombo("tab", .control)]
        case .previousBot: [KeyCombo("tab", [.control, .shift])]
        // [ and ] need ⌥ on German and other keyboards.
        case .back: [KeyCombo("left", [.command, .control])]
        case .forward: [KeyCombo("right", [.command, .control])]
        case .moreEffort: [KeyCombo("+", [.command, .option]), KeyCombo("+", [.command, .option, .shift])]
        case .lessEffort: [KeyCombo("_", [.command, .option, .shift])]
        case .shortcuts: [KeyCombo("/", [.command, .shift])]
        case .textLarger: [KeyCombo("+", .command), KeyCombo("+", [.command, .shift]), KeyCombo("=", [.command, .shift])]
        case .textSmaller: [KeyCombo("_", [.command, .shift])]
        default: []
        }
    }

    public var symbol: String {
        switch self {
        case .palette: "command"
        case .searchMessages: "text.magnifyingglass"
        case .find: "magnifyingglass"
        case .findNext: "chevron.down"
        case .findPrevious: "chevron.up"
        case .previousQuestion: "arrow.up.message"
        case .nextQuestion: "arrow.down.message"
        case .reply: "arrowshape.turn.up.left.fill"
        case .editQueued: "pencil"
        case .steerQueued: "arrow.turn.down.right"
        case .sendQueuedNow: "forward.end.fill"
        case .inbox: "tray.fill"
        case .routines: "clock.arrow.circlepath"
        case .meetings: "person.wave.2.fill"
        case .joinCall: "phone.arrow.up.right.fill"
        case .recordCall: "record.circle"
        case .tasks: "square.stack.3d.up.fill"
        case .files: "folder.fill"
        case .pages: "doc.richtext.fill"
        case .skills: "sparkles"
        case .usage: "chart.bar.fill"
        case .settings: "gearshape.fill"
        case .addMail: "envelope"
        case .connections: "puzzlepiece.extension.fill"
        case .secrets: "key.fill"
        case .nextBot: "arrow.down"
        case .previousBot: "arrow.up"
        case .nextUnread: "bell.badge.fill"
        case .back: "chevron.left"
        case .forward: "chevron.right"
        case .pinChat: "pin.fill"
        case .markUnread: "envelope.badge.fill"
        case .muteChat: "bell.slash.fill"
        case .hideChat: "eye.slash.fill"
        case .renameChat: "pencil"
        case .duplicateBot: "plus.square.on.square"
        case .openWindow: "macwindow.badge.plus"
        case .unreadOnly: "line.3.horizontal.decrease"
        case .newBot: "plus"
        case .newGroup: "person.2.fill"
        case .quickMessage: "bolt.horizontal.fill"
        case .focusMessage: "text.cursor"
        case .attach: "paperclip"
        case .captureWindow: "macwindow"
        case .captureArea: "rectangle.dashed"
        case .voice: "waveform"
        case .dictate: "mic.fill"
        case .readAloud: "speaker.wave.2.fill"
        case .brain: "brain"
        case .moreEffort: "gauge.with.dots.needle.67percent"
        case .lessEffort: "gauge.with.dots.needle.33percent"
        case .copyAnswer: "doc.on.doc"
        case .botSettings: "slider.horizontal.3"
        case .memory: "books.vertical.fill"
        case .openWork: "briefcase.fill"
        case .stop: "stop.fill"
        case .sideQuestion: "bubble.left.and.text.bubble.right"
        case .compact: "arrow.down.right.and.arrow.up.left"
        case .freshSession: "leaf"
        case .approve: "checkmark"
        case .allowAlways: "checkmark.seal"
        case .deny: "xmark"
        case .denyWithNote: "text.bubble"
        case .sidebar: "sidebar.leading"
        case .details: "sidebar.trailing"
        case .toolCalls: "wrench.and.screwdriver.fill"
        case .theme: "paintpalette.fill"
        case .textLarger: "textformat.size.larger"
        case .textSmaller: "textformat.size.smaller"
        case .textNormal: "textformat.size"
        case .reconnect: "arrow.clockwise"
        case .lock: "lock"
        case .shortcuts: "keyboard"
        case .feedback: "bubble.left.and.exclamationmark.bubble.right.fill"
        }
    }

    /// More words the command palette finds the action by.
    public var keywords: String {
        switch self {
        case .routines: "schedule cron"
        case .meetings: "calls notes transcript recordings calendar zoom teams meet"
        case .joinCall: "meeting join link zoom teams google meet notetaker"
        case .recordCall: "meeting talk microphone notes transcript start stop"
        case .tasks: "background jobs running work subagents"
        case .skills: "library instructions"
        case .pages: "documents reports dashboards trackers library"
        case .usage: "tokens cost spend limits quota plan billing"
        case .settings: "preferences options"
        case .addMail: "email address inbox imap gmail icloud outlook"
        case .memory: "remember notes knowledge"
        case .openWork: "chief of staff promises due to do"
        case .sidebar: "bot list navigation"
        case .connections: "settings mcp tools servers mail calendar"
        case .secrets: "settings vault keys passwords"
        case .nextUnread: "unread approval waiting"
        case .back, .forward: "history previous next page"
        case .pinChat: "favorite top list"
        case .markUnread: "read later badge"
        case .muteChat: "notifications silence quiet"
        case .hideChat: "archive remove list"
        case .renameChat: "name title"
        case .duplicateBot: "copy clone bot"
        case .openWindow: "separate own window"
        case .unreadOnly: "filter list new messages"
        case .newBot: "create add"
        case .newGroup: "create add group chat several bots team"
        case .quickMessage: "ask panel spotlight short any bot"
        case .focusMessage: "focus composer type"
        case .attach: "upload file"
        case .captureWindow, .captureArea: "screenshot screen picture image"
        case .voice: "talk speak microphone call"
        case .dictate: "voice speech microphone type speak"
        case .readAloud: "speak voice listen speech play pause"
        case .brain: "model agent provider"
        case .moreEffort, .lessEffort: "reasoning thinking level"
        case .copyAnswer: "clipboard response"
        case .stop: "cancel interrupt"
        case .sideQuestion: "btw quick question aside parallel"
        case .compact: "summarize context full tokens shrink"
        case .freshSession: "new clear reset context empty"
        case .details: "inspector side panel sidebar"
        case .toolCalls: "hide show steps summary"
        case .theme: "appearance look quiet glass acorn"
        case .textLarger: "font size zoom in bigger increase"
        case .textSmaller: "font size zoom out decrease"
        case .textNormal: "font size zoom actual reset default"
        case .reconnect: "refresh reload"
        case .lock: "hide password touch id privacy"
        case .shortcuts: "keys help"
        case .feedback: "help support contact bug problem report idea wish"
        case .searchMessages: "find history text conversation"
        case .find: "search text messages"
        case .findNext, .findPrevious: "search match"
        case .previousQuestion, .nextQuestion: "jump my message prompt scroll"
        case .reply: "quote answer respond"
        case .editQueued: "queue change fix waiting"
        case .steerQueued: "queue interrupt add while working"
        case .sendQueuedNow: "queue interrupt stop skip waiting"
        default: ""
        }
    }

    /// True when the action only makes sense with a bot's thread open.
    public var needsBot: Bool {
        switch self {
        case .focusMessage, .attach, .captureWindow, .captureArea, .voice, .dictate, .brain, .moreEffort, .lessEffort, .copyAnswer, .readAloud, .botSettings, .memory, .stop, .details,
             .sideQuestion, .compact, .freshSession,
             .pinChat, .markUnread, .muteChat, .hideChat, .renameChat, .duplicateBot, .openWindow,
             .find, .findNext, .findPrevious, .previousQuestion, .nextQuestion, .reply, .editQueued, .steerQueued, .sendQueuedNow: true
        default: false
        }
    }

    /// True when a chat's own window does it itself; all else happens in the main window.
    var staysInChatWindow: Bool { needsBot || [.toolCalls, .theme, .textLarger, .textSmaller, .textNormal, .reconnect].contains(self) }

    /// Keys of the buttons on an approval card. The card's buttons take
    /// them; the menus, the palette and the key handler leave them alone.
    public var isApprovalKey: Bool { AppMenu.approvals.actions.contains(self) }

    /// The action for a key press, with the user's keys.
    public static func matching(_ combo: KeyCombo) -> AppAction? {
        CustomShortcuts.stored.matching(combo)
    }
}

// MARK: - The user's own keys

/// The keys the user chose in place of the defaults. Only changed actions are
/// saved; an action with an empty list has no key. One `@AppStorage` text
/// (JSON) holds all of it, so the menus and the shortcut sheet update at once.
public struct CustomShortcuts: Equatable, Sendable, RawRepresentable {
    /// Key for `@AppStorage`.
    public static let key = "customShortcuts"

    /// Action → its key ([one]) or no key ([]).
    public var keys: [String: [KeyCombo]] = [:]

    public init() {}

    public init?(rawValue: String) {
        // A broken text gives the defaults, not a crash or lost menus.
        keys = (try? JSONDecoder().decode([String: [KeyCombo]].self, from: Data(rawValue.utf8))) ?? [:]
    }

    public var rawValue: String {
        let encoder = JSONEncoder()
        encoder.outputFormatting = .sortedKeys
        return (try? encoder.encode(keys)).flatMap { String(data: $0, encoding: .utf8) } ?? "{}"
    }

    /// The keys saved on this Mac.
    public static var stored: CustomShortcuts {
        UserDefaults.standard.string(forKey: key).flatMap(CustomShortcuts.init(rawValue:)) ?? CustomShortcuts()
    }

    public var isEmpty: Bool { keys.isEmpty }

    public func isCustom(_ action: AppAction) -> Bool { keys[action.rawValue] != nil }

    public func combo(for action: AppAction) -> KeyCombo? {
        if let custom = keys[action.rawValue] { return custom.first }
        return action.defaultCombo
    }

    /// The extra keys (⌃⇥, the + keys of other layouts) belong to the default
    /// key; they go when the user picks another key.
    public func alternates(for action: AppAction) -> [KeyCombo] {
        isCustom(action) ? [] : action.alternates
    }

    /// The action for a key press. A chosen key wins over an extra key.
    public func matching(_ combo: KeyCombo) -> AppAction? {
        AppAction.allCases.first { self.combo(for: $0) == combo }
            ?? AppAction.allCases.first { alternates(for: $0).contains(combo) }
    }

    /// Gives an action a key, or no key with nil. Another action that had
    /// this key loses it; that action comes back, so the sheet can say so.
    @discardableResult
    public mutating func set(_ combo: KeyCombo?, for action: AppAction) -> AppAction? {
        var other: AppAction?
        if let combo, let taken = AppAction.allCases.first(where: { $0 != action && self.combo(for: $0) == combo }) {
            keys[taken.rawValue] = []
            other = taken
        }
        keys[action.rawValue] = combo == action.defaultCombo ? nil : (combo.map { [$0] } ?? [])
        return other
    }

    /// Back to the default key. Another action that has that key now loses it.
    @discardableResult
    public mutating func reset(_ action: AppAction) -> AppAction? {
        set(action.defaultCombo, for: action)
    }

    /// Keys macOS or a text field owns, which an action cannot take.
    static let reserved: Set<KeyCombo> = [
        KeyCombo("q", .command), KeyCombo("w", .command), KeyCombo("c", .command),
        KeyCombo("v", .command), KeyCombo("x", .command), KeyCombo("a", .command), KeyCombo("z", .command),
        KeyCombo("z", [.command, .shift]), KeyCombo("h", .command), KeyCombo("h", [.command, .option]),
        KeyCombo("m", .command), KeyCombo("`", .command),
        KeyCombo("f", [.command, .control]), KeyCombo("q", [.command, .control]),
    ]

    /// Why a key cannot be used, or nil when it can.
    public static func problem(with combo: KeyCombo) -> String? {
        guard combo.mods.contains(.command) || combo.mods.contains(.control) else {
            return "Hold ⌘ or ⌃ and press a key."
        }
        if combo.mods == .command, let n = Int(combo.key), (1...9).contains(n) {
            return "⌘1 to ⌘9 open the bots in the list."
        }
        if reserved.contains(combo) { return "\(combo.display) belongs to macOS." }
        return nil
    }
}

// MARK: - Running an action

extension AppModel {
    /// A short note at the bottom of the window: what a key press just did.
    public struct Notice: Equatable, Sendable {
        public var text: String
        public var symbol: String
        public var stamp = Date()
    }

    /// True when the action can run now. The menus and the palette use it.
    public func canPerform(_ action: AppAction) -> Bool {
        // Also without a server: the first setup is where people get stuck.
        if action == .feedback { return !isLocked }
        guard let store, !isOnboarding, !isLocked, !action.isApprovalKey, action.worksHere else { return false }
        if let parent, !action.staysInChatWindow { return parent.canPerform(action) }
        // What runs already can still be stopped.
        if let f = action.feature, !store.has(f), !(action == .recordCall && recordings.isRecording) { return false }
        switch action {
        case .back, .forward: return canGo(back: action == .back)
        case .pinChat, .markUnread, .hideChat: return currentChat != nil && store.supportsChatList
        case .muteChat, .renameChat: return currentChat != nil
        case .openWindow: return currentChat != nil && windowChat == nil
        case .duplicateBot: return selectedBot != nil && store.supportsChatList
        case .lock: return root.system?.lock.settings.isOn == true
        case .meetings, .joinCall: return store.meetings.isSupported
        case .recordCall: return recordings.isRecording || (recordings.recorder != nil && store.meetings.isSupported)
        // ⌘F on the Files page finds files.
        case .find where selection?.isMeeting == true: return true
        case .find where selection == .files: return true
        default: break
        }
        if selectedGroup != nil {
            // A group's thread: what acts on the thread works; what changes one bot does not.
            switch action {
            case .stop: return selectedGroup?.status.state.isBusy == true
            case .quickMessage: return !store.bots.isEmpty
            // A group's queue can only be removed from.
            case .sideQuestion, .compact, .freshSession: return false
            case .voice, .brain, .moreEffort, .lessEffort, .memory, .openWork, .editQueued, .steerQueued, .sendQueuedNow: return false
            case .newGroup: return store.bots.count >= BotGroup.minMembers
            default: return true
            }
        }
        guard let bot = selectedBot else { return action == .newGroup ? store.bots.count >= BotGroup.minMembers : !action.needsBot }
        switch action {
        case .newGroup: return store.bots.count >= BotGroup.minMembers
        case .stop: return bot.status.state.isBusy
        case .sideQuestion, .compact, .freshSession: return store.turnsSupported
        case .editQueued, .sendQueuedNow: return !store.thread(for: bot).queued.isEmpty
        case .steerQueued: return bot.status.canSteer && !store.thread(for: bot).queued.isEmpty
        case .moreEffort: return BrainLevel.stepped(bot.brain, models: store.models(for: bot.brain), by: 1) != nil
        case .lessEffort: return BrainLevel.stepped(bot.brain, models: store.models(for: bot.brain), by: -1) != nil
        default: return true
        }
    }

    /// Runs an action. False when it cannot run now, so that the key goes on
    /// to whatever else wants it.
    @discardableResult
    public func perform(_ action: AppAction) -> Bool {
        if action == .feedback {
            guard canPerform(action) else { return false }
            #if os(macOS)
            if store != nil, !isOnboarding, !root.showsFeedback {
                Task {
                    // The command palette is gone from the window by then.
                    try? await Task.sleep(for: .milliseconds(60))
                    root.feedbackWindow = WindowPicture.take()
                    root.showMainWindow?()
                    root.showsFeedback = true
                }
                return true
            }
            #endif
            root.showMainWindow?()
            root.showsFeedback = true
            return true
        }
        guard let store, canPerform(action) else { return false }
        if let parent, !action.staysInChatWindow {
            parent.showMainWindow?()
            return parent.perform(action)
        }
        let bot = selectedBot
        let group = selectedGroup
        switch action {
        case .palette:
            paletteMessagesOnly = false
            showsCommandPalette.toggle()
        case .searchMessages:
            paletteMessagesOnly = true
            showsCommandPalette = true
        case .find where selection == .files: filesSearchToken += 1
        case .find where selection?.isMeeting == true: meetingFindToken += 1
        case .meetings: selection = .meetings
        case .joinCall: meetingSheet = .sendBot("")
        case .recordCall: if recordings.isRecording { recordings.stop() } else { meetingSheet = .record }
        case .find: findToken += 1
        case .findNext: findNextToken += 1
        case .findPrevious: findPreviousToken += 1
        case .previousQuestion, .nextQuestion:
            questionStep = action == .previousQuestion ? -1 : 1
            questionToken += 1
        case .reply: replyToken += 1
        case .editQueued: editQueuedToken += 1
        case .steerQueued, .sendQueuedNow:
            guard let bot, let first = store.thread(for: bot).queued.first else { return false }
            let thread = store.thread(for: bot)
            let steer = action == .steerQueued
            Task {
                do {
                    if steer {
                        if try await thread.steerQueued(first.id) == false {
                            notice = Notice(text: "The turn had ended. It runs next", symbol: "text.append")
                        }
                    } else {
                        try await thread.sendQueuedNow(first.id)
                    }
                } catch { store.lastError = AcornError.from(error) }
            }
        case .inbox: selection = .inbox
        case .routines: selection = .routines
        case .tasks: selection = .tasks
        case .files: selection = .files
        case .pages: selection = .pages
        case .skills: selection = .skills
        case .usage: selection = .usage
        case .settings:
            guard let openSettingsWindow else { return false }
            openSettingsWindow()
        case .addMail: addMailAccount()
        case .connections: openSettings(.init(.connections))
        case .secrets: openSettings(.init(.secrets))
        case .nextBot, .previousBot:
            // Bots and groups, in the sidebar's order.
            let ids = visibleChats.map(\.id)
            guard let next = Self.neighbour(of: bot?.id ?? group?.id, in: ids, by: action == .nextBot ? 1 : -1) else { return false }
            open(chat: next)
        case .nextUnread:
            // Folded sections count; hidden chats do not.
            let order = chatLayout.parts.filter { $0.kind != .hidden }.flatMap(\.entries)
            let waiting = store.chatsWithApprovals
            let needy = order.filter { $0.unreadCount > 0 || waiting.contains($0.id) }.map(\.id)
            if let next = Self.nextNeedy(after: bot?.id ?? group?.id, order: order.map(\.id), needy: needy) {
                open(chat: next)
            } else if store.inboxCount > 0 {
                selection = .inbox
            } else {
                notice = Notice(text: "No bot needs you", symbol: "checkmark.circle")
            }
        case .back, .forward: return go(back: action == .back)
        case .pinChat, .markUnread, .muteChat, .hideChat, .renameChat, .duplicateBot, .openWindow, .freshSession, .botSettings:
            return currentChat.map { perform(action, on: $0) } ?? false
        case .unreadOnly: withAnimation(Motion.gentle(Motion.standard)) { chatPrefs.unreadOnly.toggle() }
        case .newBot: showsNewBot = true
        case .newGroup: showsNewGroup = true
        case .quickMessage:
            #if os(macOS)
            QuickMessageCenter.shared.open(root)
            #endif
        case .focusMessage: composerFocusToken += 1
        case .attach: composerAttachToken += 1
        case .captureWindow, .captureArea:
            #if os(macOS)
            composerCaptureKind = action == .captureWindow ? .window : .area
            composerCaptureToken += 1
            #else
            return false
            #endif
        case .voice: composerVoiceToken += 1
        case .dictate: composerDictateToken += 1
        case .readAloud: return readLastAnswer()
        case .brain: showsBrainPickerFor = bot?.id
        case .sideQuestion: if let bot { if openSide == bot.id { openSide = nil } else { askSide(bot) } }
        case .compact: if let bot { compactSession(bot) }
        case .moreEffort, .lessEffort:
            guard let bot, let next = BrainLevel.stepped(bot.brain, models: store.models(for: bot.brain), by: action == .moreEffort ? 1 : -1) else { return false }
            if let level = BrainLevel(brain: next, models: store.models(for: next)), let i = level.index {
                notice = Notice(text: "\(level.option.name): \(BrainPicker.optionLabel(level.values[i]))", symbol: action.symbol)
            }
            Task {
                do { _ = try await store.switchBrain(botId: bot.id, to: next) } catch { store.lastError = AcornError.from(error) }
            }
        case .copyAnswer:
            guard let thread = bot.map({ store.thread(for: $0) }) ?? group.map({ store.thread(for: $0) }) else { return false }
            let last = thread.items.last { $0.kind == .assistantMessage && !($0.text ?? "").isEmpty }
            guard let text = last?.text else {
                notice = Notice(text: "No answer to copy yet", symbol: "doc.on.doc")
                return true
            }
            Clipboard.copy(text)
            notice = Notice(text: "Copied the last answer", symbol: "doc.on.doc.fill")
        case .memory:
            guard let bot else { return false }
            botSettings = .init(botId: bot.id, section: .memory)
        case .openWork:
            guard let bot else { return false }
            botSettings = .init(botId: bot.id, section: .chief)
        case .approve, .allowAlways, .deny, .denyWithNote: return false
        case .sidebar: sidebarToggleToken += 1
        case .stop:
            guard let thread = bot.map({ store.thread(for: $0) }) ?? group.map({ store.thread(for: $0) }) else { return false }
            Task { try? await thread.cancelTurn() }
        case .details:
            #if os(iOS)
            if !hasPanel { infoToken += 1; return true }
            #endif
            // A chat's own window has no side panel: its settings open.
            guard windowChat == nil else { return perform(.botSettings) }
            showsSidePanel.toggle()
        case .toolCalls:
            let defaults = UserDefaults.standard
            var display = ThreadDisplay(rawValue: defaults.string(forKey: ThreadDisplay.key) ?? "") ?? ThreadDisplay()
            let all = ThreadDisplay.ToolCalls.allCases
            display.toolCalls = all[((all.firstIndex(of: display.toolCalls) ?? 0) + 1) % all.count]
            defaults.set(display.rawValue, forKey: ThreadDisplay.key)
            notice = Notice(text: "Tool calls: \(display.toolCalls.title)", symbol: action.symbol)
        case .theme:
            let all = AcornTheme.allCases
            let next = all[((all.firstIndex(of: AcornTheme.stored) ?? 0) + 1) % all.count]
            UserDefaults.standard.set(next.rawValue, forKey: AcornTheme.key)
            notice = Notice(text: "Theme: \(next.title)", symbol: action.symbol)
        case .lock: root.system?.lock.lockNow()
        case .textLarger: return changeTextSize(by: 1)
        case .textSmaller: return changeTextSize(by: -1)
        case .textNormal: return changeTextSize(by: 0)
        case .reconnect:
            store.reconnectNow()
            notice = Notice(text: "Reconnecting", symbol: action.symbol)
        case .feedback: return false // done above
        case .shortcuts: showsShortcuts = true
        }
        return true
    }

    /// Opens a bot's or a group's thread by id.
    func open(chat id: String) {
        if store?.group(id) != nil { open(group: id) } else { open(bot: id) }
    }

    /// The bot before or after one in the list; the list goes round. With no
    /// bot open: the first one down, the last one up.
    nonisolated static func neighbour(of id: String?, in ids: [String], by delta: Int) -> String? {
        guard !ids.isEmpty else { return nil }
        guard let id, let i = ids.firstIndex(of: id) else { return delta > 0 ? ids.first : ids.last }
        guard ids.count > 1 else { return nil }
        return ids[(i + delta + ids.count) % ids.count]
    }

    /// The next bot with something for the reader, looking down the list from
    /// the open bot and round to the top. Not the open bot itself.
    nonisolated static func nextNeedy(after id: String?, order: [String], needy: [String]) -> String? {
        let start = id.flatMap { order.firstIndex(of: $0) }.map { $0 + 1 } ?? 0
        let rotated = Array(order[min(start, order.count)...] + order[..<min(start, order.count)])
        return rotated.first { needy.contains($0) && $0 != id }
    }
}

/// The note for a key press, at the bottom of the window. It goes away by itself.
struct NoticeToast: View {
    @Environment(AppModel.self) private var app

    var body: some View {
        if let notice = app.notice {
            Label(notice.text, systemImage: notice.symbol)
                .font(.acornCallout.weight(.medium))
                .foregroundStyle(AcornColor.ink)
                .padding(.horizontal, 14).padding(.vertical, 8)
                .acornFloating(in: Capsule())
                .padding(.bottom, 92)
                // The answer to a key press: there at once, then it fades.
                .transition(.asymmetric(insertion: .identity, removal: .opacity))
                .allowsHitTesting(false)
                .accessibilityAddTraits(.updatesFrequently)
                .task(id: notice) {
                    Speak.now(notice.text)
                    try? await Task.sleep(for: .seconds(1.6))
                    if app.notice == notice { app.notice = nil }
                }
        }
    }
}

// MARK: - Shortcut sheet

#if os(macOS)
/// Every shortcut on one page (⌘/). Click a key to change it.
struct ShortcutsSheet: View {
    @Environment(\.dismiss) private var dismiss

    var body: some View {
        SheetScaffold("Keyboard Shortcuts", size: CGSize(width: 760, height: 660), cancelTitle: nil, confirm: SheetConfirm("Done") { dismiss() }) {
            ScrollView { ShortcutsEditor(twoColumns: true).padding(24) }
        }
        .accessibilityIdentifier("shortcuts.sheet")
    }
}

/// The list of shortcuts, where a click on a key changes it. On the ⌘/
/// page (two columns) and in Settings › Shortcuts (one column).
struct ShortcutsEditor: View {
    var twoColumns: Bool
    @AppStorage(CustomShortcuts.key) private var custom = CustomShortcuts()
    /// The action whose new key is being typed.
    @State private var recording: AppAction?
    /// What the last key press did, under the action's row.
    @State private var message: (action: AppAction, text: String)?
    @State private var recorder = KeyRecorder()

    /// Shortcuts that are not in the action list: they belong to a field or
    /// a picker. They cannot be changed.
    static func fixed(_ send: SendKey) -> [(group: String, rows: [(keys: String, title: String)])] {
        [
            ("Message", [(send.keys, "Send"), (send.newLineKeys, "New line"), ("⇥", "Use the suggested message"), ("esc esc", "Stop the bot"),
                         ("A–Z", "Start a message from anywhere in a thread")]),
            ("Brain picker", [("↑ ↓", "Move through the models"), ("↩", "Choose"), ("← →", "Change the effort")]),
        ]
    }
    @AppStorage(SendKey.storageKey) private var sendKey: SendKey = .return
    static let botNumbers: [(keys: String, title: String)] = [("⌘1 – ⌘9", "Open a bot by its place in the list. Hold ⌘ to see the numbers")]

    var body: some View {
        VStack(alignment: .leading, spacing: 20) {
            HStack(alignment: .firstTextBaseline, spacing: 12) {
                Text("Click a key to change it, then press the new keys. ⌫ removes the key, esc stops.")
                    .font(.acornCallout).foregroundStyle(AcornColor.inkSecondary)
                    .fixedSize(horizontal: false, vertical: true)
                Spacer(minLength: 0)
                if !custom.isEmpty {
                    Button("Restore Defaults") {
                        stopRecording()
                        custom = CustomShortcuts()
                        message = nil
                    }
                    .buttonStyle(.acornSecondary(small: true))
                    .accessibilityIdentifier("shortcuts.restore")
                }
            }
            if !twoColumns { QuickMessageSettings() }
            if twoColumns {
                HStack(alignment: .top, spacing: 28) {
                    VStack(alignment: .leading, spacing: 20) { ForEach([AppMenu.app, .file, .find, .view, .go], id: \.self, content: menu) }
                    VStack(alignment: .leading, spacing: 20) {
                        ForEach([AppMenu.message, .bot, .approvals], id: \.self, content: menu)
                        fixedGroups
                    }
                }
            } else {
                ForEach(AppMenu.allCases, id: \.self, content: menu)
                fixedGroups
            }
        }
        .onDisappear { stopRecording() }
    }

    /// The shortcuts in the order of the menus.
    private func menu(_ menu: AppMenu) -> some View {
        VStack(alignment: .leading, spacing: 6) {
            group(menu.rawValue, actions: menu.shortcuts, fixed: menu == .go ? Self.botNumbers : [])
            if menu == .approvals {
                Text("For the buttons on an approval card in a thread or the inbox.")
                    .font(.acornCaption).foregroundStyle(AcornColor.inkTertiary)
            }
        }
    }

    @ViewBuilder private var fixedGroups: some View {
        ForEach(Self.fixed(sendKey), id: \.group) { group($0.group, actions: [], fixed: $0.rows) }
    }

    private func group(_ title: String, actions: [AppAction], fixed: [(keys: String, title: String)]) -> some View {
        VStack(alignment: .leading, spacing: 0) {
            Text(title).acornSectionLabel().padding(.bottom, 6)
            VStack(spacing: 0) {
                ForEach(Array(actions.enumerated()), id: \.element) { i, action in
                    actionRow(action)
                    if i < actions.count - 1 || !fixed.isEmpty { Divider().padding(.leading, 12) }
                }
                ForEach(Array(fixed.enumerated()), id: \.offset) { i, row in
                    HStack(spacing: 10) {
                        Text(row.title).font(.acornBody).foregroundStyle(AcornColor.ink)
                        Spacer(minLength: 8)
                        KeyCap(row.keys, prominent: true)
                    }
                    .padding(.horizontal, 12).padding(.vertical, 7)
                    if i < fixed.count - 1 { Divider().padding(.leading, 12) }
                }
            }
            .acornSurface(radius: Radius.m)
        }
        .frame(maxWidth: .infinity, alignment: .leading)
    }

    private func actionRow(_ action: AppAction) -> some View {
        let isRecording = recording == action
        let combo = custom.combo(for: action)
        return VStack(alignment: .leading, spacing: 3) {
            HStack(spacing: 8) {
                Text(action.title.replacingOccurrences(of: "…", with: "")).font(.acornBody).foregroundStyle(AcornColor.ink)
                Spacer(minLength: 8)
                if custom.isCustom(action) && !isRecording {
                    Button { set(nil, reset: true, for: action) } label: {
                        Image(systemName: "arrow.uturn.backward").font(.system(size: 10, weight: .semibold))
                    }
                    .buttonStyle(.plain).foregroundStyle(AcornColor.inkTertiary)
                    .help("Back to \(action.defaultCombo.display)")
                    .accessibilityLabel("Restore the default key")
                }
                Button { isRecording ? stopRecording() : startRecording(action) } label: {
                    if isRecording {
                        Text("Type keys…")
                            .font(.system(size: 11.5, weight: .medium, design: .rounded))
                            .foregroundStyle(AcornColor.accent)
                            .padding(.horizontal, 6).padding(.vertical, 1.5)
                            .acornSurface(AcornColor.accentSoft, radius: Radius.xs, stroke: AcornColor.accent.opacity(0.5))
                    } else if let combo {
                        KeyCap(combo.display, prominent: true)
                    } else {
                        Text("No key").font(.acornCaption).foregroundStyle(AcornColor.inkTertiary)
                            .padding(.horizontal, 6).padding(.vertical, 1.5)
                            .acornOutline(radius: Radius.xs, dash: [3, 2])
                    }
                }
                .buttonStyle(.plain)
                .help(isRecording ? "Press the new keys" : "Change the key")
                .accessibilityIdentifier("shortcut.\(action.rawValue)")
            }
            if let message, message.action == action {
                Text(message.text).font(.acornCaption).foregroundStyle(AcornColor.inkSecondary)
                    .fixedSize(horizontal: false, vertical: true)
            }
        }
        .padding(.horizontal, 12).padding(.vertical, 7)
        .background(isRecording ? AcornColor.accentSoft.opacity(0.5) : .clear)
        .contextMenu {
            Button("Change Key") { startRecording(action) }
            Button("Remove Key") { set(nil, for: action) }.disabled(combo == nil)
            Button("Restore Default (\(action.defaultCombo.display))") { set(nil, reset: true, for: action) }.disabled(!custom.isCustom(action))
        }
    }

    private func startRecording(_ action: AppAction) {
        recording = action
        message = nil
        recorder.start { event in
            switch event {
            case .cancel: stopRecording()
            case .remove: set(nil, for: action); stopRecording()
            case .combo(let combo):
                if let problem = CustomShortcuts.problem(with: combo) {
                    message = (action, problem)   // keep listening for a better key
                } else {
                    set(combo, for: action)
                    stopRecording()
                }
            }
        }
    }

    private func stopRecording() {
        recorder.stop()
        recording = nil
    }

    /// Saves a key (or no key, or the default) and says which action lost it.
    private func set(_ combo: KeyCombo?, reset: Bool = false, for action: AppAction) {
        var next = custom
        let lost = reset ? next.reset(action) : next.set(combo, for: action)
        custom = next
        if let lost {
            message = (action, "Taken from “\(lost.title.replacingOccurrences(of: "…", with: ""))”, which now has no key.")
        } else if message?.action == action {
            message = nil
        }
    }
}

/// Listens for the next key press while a shortcut is being changed. The key
/// goes nowhere else: not to the menus, not to the sheet's buttons.
@MainActor
final class KeyRecorder {
    enum Press { case combo(KeyCombo), remove, cancel }
    private var monitor: Any?
    /// The place of the last key on the keyboard.
    private(set) var keyCode: UInt16 = 0

    func start(_ handler: @escaping @MainActor (Press) -> Void) {
        stop()
        monitor = NSEvent.addLocalMonitorForEvents(matching: .keyDown) { [weak self] event in
            MainActor.assumeIsolated {
                self?.keyCode = event.keyCode
                handler(Self.press(event))
            }
            return nil
        }
    }

    func stop() {
        if let monitor { NSEvent.removeMonitor(monitor) }
        monitor = nil
    }

    static func press(_ event: NSEvent) -> Press {
        let flags = event.modifierFlags.intersection([.command, .shift, .option, .control])
        if flags.isEmpty, event.keyCode == 53 { return .cancel }                      // esc
        if flags.isEmpty, event.keyCode == 51 || event.keyCode == 117 { return .remove } // ⌫ and ⌦
        if let combo = MacShortcuts.combo(keyCode: event.keyCode, characters: event.charactersIgnoringModifiers, flags: flags) {
            return .combo(combo)
        }
        // No ⌘ or ⌃: give it back as a combination so the sheet can say why it cannot be used.
        return .combo(KeyCombo((event.charactersIgnoringModifiers ?? "").lowercased(), []))
    }
}
#endif
