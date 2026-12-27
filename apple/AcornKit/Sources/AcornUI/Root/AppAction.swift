import SwiftUI

/// Everything the Mac app does from the keyboard. This one list drives the
/// key handler, the menus, the command palette and the shortcut sheet.
public enum AppAction: String, CaseIterable, Identifiable, Sendable {
    case palette, searchMessages, inbox, routines, meetings, tasks, files, pages, skills, usage, connections, secrets, settings, addMail
    case joinCall, recordCall
    case nextBot, previousBot, nextUnread, back, forward
    case pinChat, markUnread, muteChat, hideChat, renameChat, duplicateBot, shareBot, exportChat, openWindow
    case newBot, newGroup, importBot, quickMessage, focusMessage, attach, captureWindow, captureArea, voice, dictate, brain, moreEffort, lessEffort, copyAnswer, readAloud, botSettings, memory, openWork, stop
    case sideQuestion, compact, freshSession
    case find, findNext, findPrevious, previousQuestion, nextQuestion, reply
    case editQueued, steerQueued, sendQueuedNow
    case approve, allowAlways, deny, denyWithNote
    case sidebar, unreadOnly, details, toolCalls, theme, textLarger, textSmaller, textNormal, reconnect, lock, whatsNew, shortcuts, feedback

    public var id: String { rawValue }

    /// The part of Acorn it belongs to: with that turned off, the action is
    /// not in the menus and its keys do nothing.
    var feature: Feature? {
        switch self {
        case .joinCall, .recordCall: .meetings
        case .voice, .dictate, .readAloud: .voice
        default: page?.feature
        }
    }

    /// The page of the Library that the action opens: it has the same name.
    var page: LibraryPage? { LibraryPage(rawValue: rawValue) }

    public var title: String { name.text }
    /// As a name in a list, not as a button: without the dots.
    var plainTitle: String { title.replacingOccurrences(of: "…", with: "") }

    /// The title before it is translated. Its key is English in every language.
    var name: LocalizedStringResource {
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
        case .routines: LibraryPage.routines.name
        case .meetings: LibraryPage.meetings.name
        case .tasks: LibraryPage.tasks.name
        case .files: LibraryPage.files.name
        case .pages: LibraryPage.pages.name
        case .skills: LibraryPage.skills.name
        case .usage: LibraryPage.usage.name
        case .joinCall: "Send a Bot to a Call…"
        case .recordCall: "Record a Call or Talk…"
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
        case .shareBot: "Share as File…"
        case .exportChat: "Export…"
        case .openWindow: "Open in New Window"
        case .unreadOnly: "Show Unread Only"
        case .newBot: "New Bot…"
        case .newGroup: "New Group…"
        case .importBot: "Import a Bot…"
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
        case .whatsNew: "What's New"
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
        case .shareBot: KeyCombo("b", [.command, .control])
        case .exportChat: KeyCombo("x", [.command, .shift])
        case .openWindow: KeyCombo("o", [.command, .control])
        case .unreadOnly: KeyCombo("l", [.command, .control])
        case .newBot: KeyCombo("n", .command)
        case .newGroup: KeyCombo("n", [.command, .shift])
        case .importBot: KeyCombo("i", [.command, .control])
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
        case .whatsNew: KeyCombo("w", [.command, .control])
        case .shortcuts: KeyCombo("/", .command)
        case .feedback: KeyCombo("b", [.command, .option])
        }
    }

    /// The key the action has now: the user's choice, else the default.
    /// Nil when the user removed the key.
    public var combo: KeyCombo? { CustomShortcuts.stored.combo(for: self) }

    /// A tooltip with the action's key, as in "Stop (⌘.)"; without one when
    /// the user removed the key.
    public func hint(_ text: String) -> String { CustomShortcuts.stored.hint(text, for: self) }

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
        case .routines: LibraryPage.routines.symbol
        case .meetings: LibraryPage.meetings.symbol
        case .tasks: LibraryPage.tasks.symbol
        case .files: LibraryPage.files.symbol
        case .pages: LibraryPage.pages.symbol
        case .skills: LibraryPage.skills.symbol
        case .usage: LibraryPage.usage.symbol
        case .joinCall: "phone.arrow.up.right.fill"
        case .recordCall: "record.circle"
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
        case .shareBot: "square.and.arrow.up"
        case .exportChat: "square.and.arrow.down.on.square"
        case .openWindow: "macwindow.badge.plus"
        case .unreadOnly: "line.3.horizontal.decrease"
        case .newBot: "plus"
        case .newGroup: "person.2.fill"
        case .importBot: "square.and.arrow.down"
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
        case .whatsNew: "gift"
        case .shortcuts: "keyboard"
        case .feedback: "bubble.left.and.exclamationmark.bubble.right.fill"
        }
    }

    /// More words the command palette finds the action by.
    public var keywords: String {
        [moreWords?.searchWords, Locale.appIsEnglish ? nil : name.key].compactMap { $0 }.joined(separator: " ")
    }

    private var moreWords: LocalizedStringResource? {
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
        case .shareBot: "export give send acornbot"
        case .exportChat: "save markdown pdf download print archive"
        case .openWindow: "separate own window"
        case .unreadOnly: "filter list new messages"
        case .newBot: "create add"
        case .newGroup: "create add group chat several bots team"
        case .importBot: "open file shared acornbot add"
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
        case .whatsNew: "version update release notes changes help"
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
        default: nil
        }
    }

    /// What must be open for an action.
    enum Scope { case anywhere, chat, bot }

    /// A group is a chat too, but it has no brain, no memory and no session of its own.
    var scope: Scope {
        switch self {
        case .palette, .searchMessages, .inbox, .routines, .meetings, .tasks, .files, .pages, .skills, .usage, .connections, .secrets, .settings, .addMail,
             .joinCall, .recordCall, .nextBot, .previousBot, .nextUnread, .back, .forward, .newBot, .newGroup, .quickMessage,
             .approve, .allowAlways, .deny, .denyWithNote,
             .sidebar, .unreadOnly, .toolCalls, .theme, .textLarger, .textSmaller, .textNormal, .reconnect, .lock, .shortcuts, .feedback, .importBot, .whatsNew: .anywhere
        case .pinChat, .markUnread, .muteChat, .hideChat, .renameChat, .openWindow, .botSettings, .details, .stop,
             .focusMessage, .attach, .captureWindow, .captureArea, .dictate, .copyAnswer, .readAloud,
             .find, .findNext, .findPrevious, .previousQuestion, .nextQuestion, .reply, .exportChat: .chat
        case .duplicateBot, .shareBot, .memory, .openWork, .voice, .brain, .moreEffort, .lessEffort, .sideQuestion, .compact, .freshSession,
             .editQueued, .steerQueued, .sendQueuedNow: .bot
        }
    }

    /// True when a chat's own window does it itself; all else happens in the
    /// main window. Feedback starts there with a picture of the window in front.
    var staysInChatWindow: Bool { scope != .anywhere || [.toolCalls, .theme, .textLarger, .textSmaller, .textNormal, .reconnect, .feedback].contains(self) }

    /// Keys of the buttons on an approval card. The card's buttons take
    /// them; the menus, the palette and the key handler leave them alone.
    public var isApprovalKey: Bool { AppMenu.approvals.actions.contains(self) }

    /// The action for a key press, with the user's keys.
    public static func matching(_ combo: KeyCombo) -> AppAction? {
        CustomShortcuts.stored.matching(combo)
    }
}
