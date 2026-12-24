import SwiftUI

/// The groups of the Settings list, on the Mac and on the iPhone.
/// A new page needs a case in `SettingsSection`, its group in
/// `SettingsSection.category`, and entries in `SettingsCatalog`, so that
/// search finds it (`SettingsCatalogTests` says what is missing).
public enum SettingsCategory: String, CaseIterable, Identifiable, Sendable {
    case overview, bots, features, device, server
    public var id: String { rawValue }

    /// The overview stands alone, over the groups.
    public var title: String? {
        switch self {
        case .overview: nil
        case .bots: "Your bots"
        case .features: "Features"
        #if os(macOS)
        case .device: "This Mac"
        #else
        case .device: "This \(AuthKind.device)"
        #endif
        case .server: "Server"
        }
    }

    /// The pages of the list. One that is part of another has its row there.
    public var sections: [SettingsSection] { SettingsSection.visible.filter { $0.category == self && $0.parent == nil } }
}

extension SettingsSection {
    public var category: SettingsCategory {
        switch self {
        case .overview: .overview
        case .access, .connections, .secrets, .agents, .rules: .bots
        case .meetings, .voice, .channels, .thisMac: .features
        case .appearance, .notifications, .shortcuts, .appLock: .device
        case .server, .phone, .backup, .deleted, .about: .server
        }
    }
}

/// A place in Settings that a search hit or a link opens: the page, and the
/// row or the group on it that glows for a moment.
public struct SettingsTarget: Hashable, Sendable {
    public var section: SettingsSection
    /// The title of a `SettingsGroup`.
    public var group: String?
    /// The title of a `SettingsRow` or of a `settingsMark`.
    public var row: String?

    public init(_ section: SettingsSection, group: String? = nil, row: String? = nil) {
        self.section = section
        self.group = group
        self.row = row
    }
}

/// One thing that can be set, as search finds it.
public struct SettingsEntry: Identifiable, Hashable, Sendable {
    public enum Place: Hashable, Sendable {
        case settings(SettingsTarget)
        /// In the settings of a bot, not in the app's.
        case bot(BotSettingsSection)
    }

    public var title: String
    public var place: Place
    /// Other words for it, that are not in the title.
    var words: String
    public var id: String { "\(place)" + title }

    public var symbol: String {
        switch place {
        case .settings(let t): t.section.symbol
        case .bot(let s): s.symbol
        }
    }

    var tint: Color {
        switch place {
        case .settings(let t): t.section.tint
        case .bot(let s): s.tint
        }
    }

    /// Where it is: "Appearance › Thread".
    public var path: String {
        switch place {
        case .settings(let t): [t.section.title, t.row == nil && title == t.group ? nil : t.group].compactMap { $0 }.joined(separator: " › ")
        case .bot(let s): "In a bot’s settings › \(s.title)"
        }
    }
}

/// Every setting, with the words people look for.
public enum SettingsCatalog {
    static func entries(mac: Bool) -> [SettingsEntry] {
        var list: [SettingsEntry] = []
        func page(_ s: SettingsSection, _ words: String) {
            list.append(SettingsEntry(title: s.title, place: .settings(.init(s)), words: words))
        }
        func row(_ s: SettingsSection, _ group: String?, _ title: String, _ words: String, shown: String? = nil) {
            list.append(SettingsEntry(title: shown ?? title, place: .settings(.init(s, group: group, row: title)), words: words))
        }
        func group(_ s: SettingsSection, _ title: String, _ words: String) {
            list.append(SettingsEntry(title: title, place: .settings(.init(s, group: title)), words: words))
        }

        page(.overview, "features status summary what is on off all bots problems start")
        for f in Feature.allCases {
            list.append(SettingsEntry(title: "Turn \(f.shown.title) On or Off", place: .settings(.init(.overview, group: "Features")), words: "disable enable hide remove feature switch deactivate"))
        }
        page(.access, "permissions who may use allow bots rights table matrix")
        page(.appearance, "look design style display interface colour color")
        group(.appearance, "Theme", "acorn quiet glass colour color skin transparent look")
        row(.appearance, mac ? "Theme" : nil, "Light or dark", "dark mode night day system appearance bright black white")
        if mac {
            row(.appearance, "Text", "Text size", "font bigger larger smaller zoom scale readable letters accessibility")
        }
        if mac { row(.appearance, "Thread", "Width", "chat column narrow wide full text line length", shown: "Width of the chat") }
        row(.appearance, mac ? "Thread" : nil, "Link previews", "url website title picture card unfurl privacy internet")
        row(.appearance, "Thread", "Tool calls", "steps details actions hide show chat commands")
        row(.appearance, "Thread", "Thinking", "reasoning thoughts hide show chat")
        row(.appearance, mac ? "Thread" : nil, "Line after each answer", "time tokens cost model summary duration usage footer")
        if mac { row(.appearance, "Message field", "Send with", "enter return key command new line shortcut composer") }
        row(.appearance, mac ? "Message field" : nil, "While a bot works, Send…", "queue steer interrupt enter return key busy composer")
        row(.appearance, mac ? "Message field" : nil, "Suggest the next message", "suggestion proposal autocomplete next prompt ghost text model")

        page(.notifications, "alerts push banners")
        row(.notifications, "Notifications", "Show notifications", "alerts push banners turn off silence mute do not disturb")
        row(.notifications, "Notify me about", "Approvals and questions", "alerts permission ask ok")
        row(.notifications, "Notify me about", "Answers", "alerts replies messages new")
        row(.notifications, "Notify me about", "Notes and routine results", "alerts inbox schedule reports")
        row(.notifications, "Notify me about", "Errors", "alerts problems failed")
        row(.notifications, "Notify me about", "Play a sound", "alerts audio noise silent quiet mute")
        row(.notifications, nil, mac ? "Badge on the Dock icon" : "Badge on the app icon", "count number red unread dock")
        if !mac {
            row(.notifications, "Live Activity", "Show working bots", "dynamic island lock screen progress status live activity")
        }

        page(.appLock, "face id touch id fingerprint password passcode code privacy security protect")
        row(.appLock, mac ? "App Lock" : nil, "Lock Acorn", "face id touch id fingerprint password passcode code privacy security protect biometric")
        row(.appLock, mac ? "App Lock" : nil, "Lock", "delay after minutes immediately time face id touch id", shown: "When Acorn locks")
        row(.appLock, nil, "Hide content outside Acorn", "privacy app switcher widgets notifications siri spotlight names preview")

        page(.voice, "speech talk speak microphone audio sound call")
        row(.voice, "Microphone and speaker", "Microphone", "input audio device headset airpods hear")
        row(.voice, "Microphone and speaker", "Speaker", "output audio device headphones airpods sound")
        if !mac { row(.voice, "Microphone and speaker", "Other speakers", "airplay airpods bluetooth output") }
        row(.voice, "Dictation", "Language", "speech to text transcribe write german english spoken", shown: "Dictation language")
        row(.voice, "Reading aloud", "Read with", "text to speech elevenlabs device voice listen")
        row(.voice, "Reading aloud", "Voice of this device", "text to speech siri system listen")
        row(.voice, "Reading aloud", "Speed", "faster slower rate listen", shown: "Reading speed")
        row(.voice, "Calls", "When a bot answers", "wake word name quiet listen hands free call always")
        row(.voice, "Calls", "Talk without the name", "openrouter key conversation wake word")
        row(.voice, "Calls", "Call words", "wake word name nickname listen call")
        group(.voice, "Names and terms", "dictionary pronunciation vocabulary spelling words mishears")
        group(.voice, "Calls", "elevenlabs key phone voice mode talk conversation")
        row(.voice, "Calls", "Voice", "elevenlabs speaker sound of the bot", shown: "Voice in calls")
        row(.voice, "Calls", "Model", "elevenlabs quality latency", shown: "Voice model in calls")
        row(.voice, "Calls", "Language", "elevenlabs german english spoken", shown: "Language of calls")
        row(.voice, "Calls", "Second language", "two languages bilingual german english spoken")
        row(.voice, "Calls", "Speed", "faster slower rate elevenlabs", shown: "Speed of the voice in calls")
        row(.voice, "Calls", "Let me interrupt", "barge in stop talking elevenlabs")
        row(.voice, "Calls", "Quick replies", "fast answers latency elevenlabs")
        row(.voice, "Calls", "Who talks", "model brain elevenlabs agent")

        if mac {
            page(.shortcuts, "keyboard keys hotkeys commands key combination")
            row(.shortcuts, "Quick message", "Quick message from any app", "global hotkey shortcut spotlight launcher panel anywhere system wide keyboard")
            row(.shortcuts, "Quick message", "Key", "global hotkey shortcut change record conflict", shown: "Key of the quick message")
            page(.thisMac, "computer control local desktop this mac")
            group(.thisMac, "Bots that may use a Mac", "computer control permission access")
            group(.thisMac, "Let bots use this Mac", "computer control screen mouse keyboard click remote")
            group(.thisMac, "Permissions", "screen recording accessibility macos system privacy")
            row(.thisMac, "Allowed actions", "Shell commands", "terminal run script bash zsh")
            row(.thisMac, "Allowed actions", "AppleScript", "automation apps script")
            page(.phone, "install app ios ipad mobile sideload xcode download handy")
            group(.phone, "What it needs", "xcode apple account id developer mode team free")
            row(.phone, nil, "Install Acorn on iPhone", "sideload put app phone ios sign again renew expired")
            row(.phone, "Without Xcode", "The iPhone app as a file", "ipa altstore sideloadly download")
        }
        page(.agents, "agents api keys model provider llm claude codex gemini")
        group(.agents, "Agents", "claude code codex gemini acp subscription sign in log in install brain model")
        group(.agents, "Updates", "new version upgrade agents acp check latest")
        row(.agents, "Updates", "Update agents automatically", "auto new version upgrade acp")
        group(.agents, "API keys", "anthropic openai openrouter google key token provider pay local ollama endpoint")
        group(.agents, "When a brain can’t work", "fallback backup limit rate limit error retry other model")

        page(.rules, "approvals permissions rules allow deny always ask security safety")
        row(.rules, "Safety check", "A second model looks at risky actions", "guard security review automatic approval protect")
        row(.rules, "Safety check", "Be strict after text from others", "prompt injection email web security protect")
        row(.rules, "Safety check", "Model of the check", "guard security review brain")
        row(.rules, nil, "Decided without you", "log history automatic approvals audit list")
        group(.rules, "Rules", "always allow never deny ask commands policy")
        row(.rules, "Waiting", "A card waits", "approval timeout expire how long minutes hours")

        page(.connections, "mcp servers tools integrations plugins apps github linear notion mail apple")
        group(.connections, "Mail accounts", "email e-mail mail mailbox inbox add address icloud gmail outlook gmx imap smtp app password sending")
        group(.connections, "Apple apps", "apple data calendar reminders contacts notes mail messages health location icloud events appointments")
        group(.connections, "Services", "mcp servers tools integrations")
        row(.connections, "Mail options", "Mail kept on the server", "email search copy days older history keep local offline")
        row(.connections, "Mail options", "Sign-in at Microsoft", "email outlook exchange hotmail office 365 oauth app id client entra azure")
        group(.connections, "Accounts that start routines", "github linear events trigger webhook")
        page(.secrets, "passwords tokens api keys vault credentials env")
        page(.channels, "telegram email mail zoho messenger bot father chat phone")
        list.append(SettingsEntry(title: "Telegram", place: .settings(.init(.channels)), words: "messenger bot father token chat phone channel"))
        list.append(SettingsEntry(title: "Email to bots", place: .settings(.init(.channels)), words: "zoho mail mailbox inbox channel"))

        page(.meetings, "calls notetaker recording transcript notes google meet teams zoom webex attendee")
        group(.meetings, "Joining calls", "attendee set up install service google meet teams webex notetaker")
        row(.meetings, "Joining calls", "Zoom", "keys client id secret sdk app")
        row(.meetings, "In the call", "Bot for meetings", "which notetaker assistant")
        row(.meetings, "In the call", "Name in the call", "notetaker shown participant")
        row(.meetings, "In the call", "Message when joining", "announce chat hello")
        row(.meetings, "In the call", "Wait to be let in", "lobby waiting room minutes timeout")
        group(.meetings, "Calendars", "ics ical google outlook feed events")
        row(.meetings, "Calendars", "Join calendar meetings", "automatic auto join by itself")
        row(.meetings, "Calendars", "Which calls", "automatic auto join others alone", shown: "Which calls a bot joins")
        row(.meetings, "Calendars", "Calendar address", "ics ical webcal google outlook feed")
        row(.meetings, "Calendars", "Cal.com", "bookings key api video recordings")
        row(.meetings, "Transcript and notes", "Transcription", "elevenlabs scribe speech to text key")
        row(.meetings, "Transcript and notes", "Spoken language", "german english detect", shown: "Language of meetings")
        row(.meetings, "Transcript and notes", "Write notes after a meeting", "summary actions automatic")
        row(.meetings, "Transcript and notes", "Your wishes for the notes", "style format instructions summary template")
        row(.meetings, "Transcript and notes", "All bots can read all calls", "access privacy share transcripts permission")
        if mac { row(.meetings, "On the Mac", "Offer to take notes", "detect call ask record prompt") }
        row(.meetings, "Sound files", "Used on the server", "storage space audio size disk", shown: "Space of meeting sound")
        row(.meetings, "Sound files", "Put sound into backups", "audio recordings backup size")

        page(.server, "connection host address devices url network")
        group(.server, "Server", "version host uptime address url status")
        group(.server, "Pair another device", "qr code iphone add phone connect new login code")
        group(.server, "Devices", "remove sign out phone mac paired sessions security")
        row(.server, nil, "Add Another Server…", "second connect account switch")
        row(.server, nil, "Sign Out…", "log out disconnect leave forget")

        page(.backup, "backup restore export save copy disk space storage recovery")
        group(.backup, "Back up now", "save copy export download snapshot manual")
        group(.backup, "Backups", "restore recover download delete list safety copy")
        row(.backup, "Automatic backups", "Back up", "schedule daily weekly automatic nightly", shown: "Automatic backups")
        row(.backup, "Automatic backups", "Time", "schedule clock hour when night", shown: "Time of the backup")
        row(.backup, "Automatic backups", "Day", "schedule weekday week when", shown: "Day of the backup")
        row(.backup, "Automatic backups", "Keep", "how many number retention old delete", shown: "Backups to keep")
        row(.backup, "Automatic backups", "Room for all backups", "limit size maximum gigabytes disk")
        group(.backup, "From a file", "restore import upload move new server password")
        group(.backup, "Disk of the server", "storage space free full usage gigabytes low")

        page(.deleted, "trash bin undo restore bring back recover removed")
        page(.about, "version build number app info")
        row(.about, "Help Acorn", "Send Feedback", "bug problem report idea wish contact support help")
        if UsageNumbers.shared.isAvailable {
            row(.about, "Help Acorn", "Share anonymous numbers", "telemetry analytics statistics tracking privacy usage")
        }
        if mac {
            row(.about, "New versions", "Update", "upgrade new version release download", shown: "Update Acorn")
            row(.about, "New versions", "Look every day", "automatic update check version", shown: "Look for new versions")
        }

        func bot(_ s: BotSettingsSection, _ title: String, _ words: String) {
            list.append(SettingsEntry(title: title, place: .bot(s), words: words))
        }
        bot(.profile, "Name and look of a bot", "avatar picture shape tangram blob colour color role handle rename")
        bot(.profile, "Notifications of one bot", "mute silence alerts")
        bot(.profile, "Voice of one bot", "speak elevenlabs")
        bot(.brain, "Model of a bot", "brain llm effort provider claude codex gpt sonnet opus thinking")
        bot(.instructions, "Instructions of a bot", "prompt personality rules history versions restore compare system prompt")
        bot(.memory, "Memory of a bot", "remember forget facts knowledge notes reach pinned")
        bot(.chief, "Chief of Staff", "open work promises brief morning interruptions quiet hours budget assistant to do")
        bot(.routines, "Routines of a bot", "schedule cron daily automatic trigger")
        bot(.access, "What a bot may use", "access connections mcp tools integrations permissions abilities allow")
        bot(.access, "Mail accounts of a bot", "email mailbox inbox read send access")
        bot(.access, "Apple data of a bot", "calendar reminders contacts mail notes")
        bot(.access, "Secrets of a bot", "passwords tokens keys")
        bot(.access, "Commands and internet of a bot", "shell terminal network web manage bots abilities computer screen mouse")
        bot(.permissions, "How often a bot asks", "approvals autonomous balanced careful permissions rules")
        return list
    }

    public static var all: [SettingsEntry] {
        #if os(macOS)
        entries(mac: true)
        #else
        entries(mac: false)
        #endif
    }

    /// Words in any order; each must be found. The title counts more than the
    /// other words, a page more than a row with the same score.
    public static func search(_ query: String, in list: [SettingsEntry] = all, limit: Int = 30) -> [SettingsEntry] {
        let terms = fold(query).split(whereSeparator: { !$0.isLetter && !$0.isNumber }).map(String.init)
        guard !terms.isEmpty else { return [] }
        return list.enumerated().compactMap { i, e -> (Int, Int, SettingsEntry)? in
            let title = words(e.title), other = words(e.words), path = words(e.path)
            var total = 0
            for t in terms {
                let s = score(t, title) * 3 + max(score(t, other) * 2, score(t, path))
                guard s > 0 else { return nil }
                total += s
            }
            if fold(e.title).hasPrefix(terms.joined(separator: " ")) { total += 40 }
            if case .settings(let t) = e.place { total += t.row == nil && t.group == nil ? 3 : 2 }
            return (total, i, e)
        }
        .sorted { $0.0 == $1.0 ? $0.1 < $1.1 : $0.0 > $1.0 }
        .prefix(limit).map(\.2)
    }

    private static func fold(_ s: String) -> String { s.folding(options: [.caseInsensitive, .diacriticInsensitive], locale: nil) }
    private static func words(_ s: String) -> [String] {
        fold(s).split(whereSeparator: { !$0.isLetter && !$0.isNumber }).map(String.init)
    }

    /// Whole word, start of a word, inside a word (3 letters and more), or one
    /// letter wrong in a long word.
    private static func score(_ term: String, _ words: [String]) -> Int {
        var best = 0
        for w in words {
            if w == term { return 12 }
            if w.hasPrefix(term) { best = max(best, 9) }
            else if term.count >= 3, w.contains(term) { best = max(best, 5) }
            else if term.count >= 5, abs(w.count - term.count) <= 1, nearly(term, w) { best = max(best, 4) }
        }
        return best
    }

    /// At most one letter added, missing, changed, or two swapped.
    static func nearly(_ a: String, _ b: String) -> Bool {
        let x = Array(a), y = Array(b)
        var i = 0
        while i < min(x.count, y.count), x[i] == y[i] { i += 1 }
        func same(_ m: Int, _ n: Int) -> Bool { x.dropFirst(m).elementsEqual(y.dropFirst(n)) }
        return same(i + 1, i + 1) || same(i + 1, i) || same(i, i + 1)
            || (i + 1 < x.count && i + 1 < y.count && x[i] == y[i + 1] && x[i + 1] == y[i] && same(i + 2, i + 2))
    }
}
