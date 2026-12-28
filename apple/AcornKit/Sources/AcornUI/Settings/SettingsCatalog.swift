import AcornKit
import SwiftUI

/// The groups of the Settings list, on the Mac and on the iPhone.
/// A new page needs a case in `SettingsSection`, its group in
/// `SettingsSection.category`, and entries in `SettingsCatalog`, so that
/// search finds it (`SettingsCatalogTests` says what is missing).
public enum SettingsCategory: String, CaseIterable, Identifiable, Sendable {
    case app, bots, features, server, about
    public var id: String { rawValue }

    /// About stands alone, below the groups.
    public var title: String? {
        switch self {
        case .app: String(localized: "App")
        case .bots: String(localized: "Bots")
        case .features: String(localized: "Features")
        case .server: String(localized: "Server")
        case .about: nil
        }
    }

    /// The pages of the list. One that is part of another has its row there.
    public var sections: [SettingsSection] { SettingsSection.visible.filter { $0.category == self && $0.parent == nil } }
}

extension SettingsSection {
    public var category: SettingsCategory {
        switch self {
        case .general, .appearance, .notifications, .ntfy, .shortcuts, .appLock: .app
        case .agents, .access, .connections, .secrets, .rules: .bots
        case .features, .meetings, .voice, .channels, .thisMac: .features
        case .server, .addresses, .limits, .troubleshooting, .devices, .phone, .backup, .storage, .deleted: .server
        case .about: .about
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

    /// nil when it is the whole page.
    var spot: SettingsSpot? { group == nil && row == nil ? nil : SettingsSpot(group: group, row: row) }
}

/// The row or the group that glows, on whatever page it is.
public struct SettingsSpot: Hashable, Sendable {
    var group: String?
    var row: String?
}

/// One thing that can be set, as search finds it.
public struct SettingsEntry: Identifiable, Hashable, Sendable {
    public enum Place: Hashable, Sendable {
        case settings(SettingsTarget)
        /// In the settings of a bot, not in the app's: the page, and the title of a row on it.
        case bot(BotSettingsSection, row: String? = nil)
    }

    public var title: String
    public var place: Place
    /// Other words for it, that are not in the title.
    var words: String
    /// It stands on a page that every device has, but only a device that may do
    /// everything has it there.
    var needsEverything = false
    public var id: String { "\(place)" + title }

    public var symbol: String {
        switch place {
        case .settings(let t): t.section.symbol
        case .bot(let s, _): s.symbol
        }
    }

    var tint: Color {
        switch place {
        case .settings(let t): t.section.tint
        case .bot(let s, _): s.tint
        }
    }

    /// Where it is: "Appearance › Thread".
    public var path: String {
        switch place {
        case .settings(let t): [t.section.title, t.row == nil && title == t.group ? nil : t.group].compactMap { $0 }.joined(separator: " › ")
        case .bot(let s, _): String(localized: "Bot Settings › \(s.title)")
        }
    }
}

/// The hits on one page: the page, and the settings on it below it.
struct SettingsHits: Identifiable {
    var page: SettingsEntry
    var hits: [SettingsEntry] = []
    var id: String { page.id }
    var rows: [SettingsEntry] { [page] + hits }

    /// The page with the best hit is first.
    static func groups(_ found: [SettingsEntry]) -> [SettingsHits] {
        var groups: [SettingsHits] = []
        for e in found {
            let page = e.page
            let i = groups.firstIndex { $0.id == page.id } ?? groups.endIndex
            if i == groups.endIndex { groups.append(.init(page: page)) }
            // A group named as its page is the page.
            if e.id != page.id, e.title != page.title { groups[i].hits.append(e) }
        }
        return groups
    }
}

extension SettingsEntry {
    /// The whole page this is on.
    var page: SettingsEntry {
        switch place {
        case .settings(let t): SettingsEntry(title: t.section.title, place: .settings(.init(t.section)), words: "")
        case .bot(let s, _): SettingsEntry(title: String(localized: "Bot Settings › \(s.title)"), place: .bot(s), words: "")
        }
    }
}

extension AcornStore {
    /// What the user added: a service, a mail account, a secret. Search finds
    /// each by its name.
    var ownSettings: [SettingsEntry] {
        guard maySetUp else { return [] }
        func entries(_ group: AccessGroup, _ page: SettingsSection) -> [SettingsEntry] {
            group.items(self).map { SettingsEntry(title: title(of: $0), place: .settings(.init(page, row: title(of: $0))), words: group.title) }
        }
        return entries(.services, .connections) + entries(.mail, .connections) + entries(.calendars, .connections) + entries(.secrets, .secrets)
    }
}

/// Every setting, with the words people look for.
public enum SettingsCatalog {
    static func entries(mac: Bool) -> [SettingsEntry] {
        var list: [SettingsEntry] = []
        // The titles must be the ones on the page: both are looked up by the same English text.
        func add(_ title: LocalizedStringResource, _ place: SettingsEntry.Place, _ words: LocalizedStringResource) {
            list.append(SettingsEntry(title: title.text, place: place, words: words.searchWords + (Locale.appIsEnglish ? "" : " " + title.key)))
        }
        func page(_ s: SettingsSection, _ words: LocalizedStringResource) {
            add(s.name, .settings(.init(s)), words)
        }
        func row(_ s: SettingsSection, _ group: LocalizedStringResource?, _ title: LocalizedStringResource, _ words: LocalizedStringResource, shown: LocalizedStringResource? = nil) {
            add(shown ?? title, .settings(.init(s, group: group.map { $0.text }, row: title.text)), words)
        }
        func group(_ s: SettingsSection, _ title: LocalizedStringResource, _ words: LocalizedStringResource) {
            add(title, .settings(.init(s, group: title.text)), words)
        }
        func needingEverything(_ entries: () -> Void) {
            let first = list.count
            entries()
            for i in first..<list.count { list[i].needsEverything = true }
        }

        page(.general, "start startup basics options preferences")
        if mac {
            row(.general, nil, "Open at login", "start startup launch automatically boot autostart")
            row(.general, nil, "Show in menu bar", "status item icon top hide menubar")
            row(.general, "Quick message", "Global shortcut", "global hotkey shortcut spotlight launcher panel anywhere system wide keyboard")
            row(.general, "Quick message", "Shortcut", "global hotkey shortcut change record conflict", shown: "Quick Message shortcut")
            row(.general, "Message field", "Send with", "enter return key command new line shortcut composer")
        }
        row(.general, "Message field", "While a bot is working", "queue steer interrupt enter return key busy composer")
        row(.general, "Message field", "Suggested replies", "suggestion proposal autocomplete next prompt ghost text model")

        page(.features, "status summary what is on off all bots start")
        for f in Feature.allCases {
            add("Turn \(f.shown.title) On or Off", .settings(.init(.features, row: f.shown.title)), "disable enable hide remove feature switch deactivate")
        }
        page(.access, "permissions who may use allow bots rights table matrix")
        page(.appearance, "look design style display interface colour color")
        group(.appearance, "Theme", "acorn quiet glass colour color skin transparent look")
        row(.appearance, "Theme", "Appearance", "dark mode night day system appearance bright black white")
        group(.appearance, "App icon", "logo picture dock home screen dark quiet glass change alternate")
        if mac {
            row(.appearance, "Text", "Text size", "font bigger larger smaller zoom scale readable letters accessibility")
        }
        if mac { row(.appearance, "Thread", "Width", "chat column narrow wide full text line length", shown: "Chat width") }
        row(.appearance, "Thread", "Link previews", "url website title picture card unfurl privacy internet")
        row(.appearance, "Thread", "Tool calls", "steps details actions hide show chat commands")
        row(.appearance, "Thread", "Thinking", "reasoning thoughts hide show chat")
        row(.appearance, "Thread", "Answer footer", "time tokens cost model summary duration usage footer")

        page(.notifications, "alerts push banners")
        row(.notifications, nil, "Show notifications", "alerts push banners turn off silence mute do not disturb")
        row(.notifications, "Notify me about", "Approvals and questions", "alerts permission ask ok")
        row(.notifications, "Notify me about", "Answers", "alerts replies messages new")
        row(.notifications, "Notify me about", "Notes and routine results", "alerts inbox schedule reports")
        row(.notifications, "Notify me about", "Errors", "alerts problems failed")
        row(.notifications, "Notify me about", "Play a sound", "alerts audio noise silent quiet mute")
        row(.notifications, nil, mac ? "Badge on the Dock icon" : "Badge on the app icon", "count number red unread dock")
        if !mac {
            row(.notifications, "Live Activity", "Show working bots", "dynamic island lock screen progress status live activity")
        }

        page(.ntfy, "push notifications iphone free apple account closed android")
        row(.ntfy, nil, "Enable ntfy", "push alerts iphone free apple account closed background android")
        row(.ntfy, "Send through ntfy", "Include message preview", "privacy content preview message push")
        row(.ntfy, "On your phone", "Test ntfy", "push try send")
        row(.ntfy, nil, "ntfy server", "own self hosted address token push")
        row(.ntfy, nil, "Reset topic", "push secret reset change")

        page(.appLock, "face id touch id fingerprint password passcode code privacy security protect")
        row(.appLock, mac ? "App Lock" : nil, "Lock Acorn", "face id touch id fingerprint password passcode code privacy security protect biometric")
        row(.appLock, mac ? "App Lock" : nil, "Lock after", "delay after minutes immediately time face id touch id", shown: "Lock timeout")
        row(.appLock, nil, "Hide content outside Acorn", "privacy app switcher widgets notifications siri spotlight names preview")

        page(.voice, "speech talk speak microphone audio sound call")
        row(.voice, "Microphone and speaker", "Microphone", "input audio device headset airpods hear")
        row(.voice, "Microphone and speaker", LocalizedStringResource("Speaker (audio device)", defaultValue: "Speaker"), "output audio device headphones airpods sound")
        if !mac { row(.voice, "Microphone and speaker", "Other speakers", "airplay airpods bluetooth output") }
        row(.voice, "Dictation", "Language", "speech to text transcribe write german english spoken", shown: "Dictation language")
        row(.voice, "Reading aloud", "Read with", "text to speech elevenlabs openai device voice listen")
        row(.voice, "Reading aloud", "System voice", "text to speech siri system listen")
        row(.voice, "Reading aloud", "Speed", "faster slower rate listen", shown: "Reading speed")
        if !mac, PhoneCalls.isOffered { row(.voice, "Calls", "Show as phone calls", "callkit lock screen dynamic island hold mute headphones") }
        row(.voice, "Calls", "When a bot answers", "wake word name quiet listen hands free call always")
        row(.voice, "Calls", "Continuous conversation", "openrouter key conversation wake word")
        row(.voice, "Calls", "Wake words", "wake word name nickname listen call")
        group(.voice, "Names and terms", "dictionary pronunciation vocabulary spelling words mishears")
        group(.voice, "Calls", "elevenlabs key phone voice mode talk conversation voice service provider")
        row(.voice, "Calls", "Speech-to-text", "speech to text recognition elevenlabs openai whisper speaches own server local provider", shown: "Call speech-to-text")
        row(.voice, "Calls", "Text-to-speech", "text to speech elevenlabs openai kokoro speaches own server local provider", shown: "Call text-to-speech")
        row(.voice, "Calls", "Test", "try check hear speak voice provider", shown: "Test voice")
        row(.voice, "Calls", "Voice", "elevenlabs speaker sound of the bot", shown: "Call voice")
        row(.voice, "Calls", "Model", "elevenlabs quality latency", shown: "Call voice model")
        row(.voice, "Calls", "Language", "elevenlabs german english spoken", shown: "Call language")
        row(.voice, "Calls", "Second language", "two languages bilingual german english spoken")
        row(.voice, "Calls", "Speed", "faster slower rate elevenlabs", shown: "Call voice speed")
        row(.voice, "Calls", "Let me interrupt", "barge in stop talking elevenlabs")
        row(.voice, "Calls", "Your voice", "teach recognize speaker voice print who speaks other people forget delete biometric", shown: "Voice recognition")
        row(.voice, "Calls", "Quick replies", "fast answers latency elevenlabs")
        row(.voice, "Calls", "Voice model", "model brain elevenlabs agent")

        if mac {
            page(.shortcuts, "keyboard keys hotkeys commands key combination")
            page(.thisMac, "computer control local desktop this mac")
            group(.thisMac, "Allowed bots", "computer control permission access")
            row(.thisMac, nil, "Let bots use this Mac", "computer control screen mouse keyboard click remote")
            row(.thisMac, "What bots can do", "See the screen", "screen recording screenshot macos system privacy permission")
            row(.thisMac, "What bots can do", "Click and type", "accessibility mouse keyboard macos system privacy permission")
            row(.thisMac, "What bots can do", "Shell commands", "terminal run script bash zsh")
            row(.thisMac, "What bots can do", "AppleScript", "automation apps script")
            page(.phone, "install app ios ipad mobile sideload xcode download handy")
            group(.phone, "Requirements", "xcode apple account id developer mode team free")
            row(.phone, nil, "Install Acorn on iPhone", "sideload put app phone ios sign again renew expired")
            row(.phone, nil, "Auto-renew and update", "sign again automatic renew expired update", shown: "Auto-renew iPhone app")
            row(.phone, "Without Xcode", "iOS app package", "ipa altstore sideloadly download")
            row(.phone, "Without Xcode", "How it works", "guide help altstore sideloadly sideload", shown: "Guide to installing without Xcode")
        }
        page(.agents, "agents api keys model provider llm claude codex gemini")
        group(.agents, "Agents", "claude code codex gemini acp subscription sign in log in install brain model")
        group(.agents, "Updates", "new version upgrade agents acp check latest")
        row(.agents, "Updates", "Update agents automatically", "auto new version upgrade acp")
        group(.agents, "API keys", "anthropic openai openrouter google key token provider pay local ollama endpoint")
        group(.agents, "Fallback", "fallback backup limit rate limit error retry other model")

        needingEverything {
            page(.rules, "approvals permissions rules allow deny always ask security safety")
            row(.rules, "Safety check", "Review risky actions", "guard security review automatic approval protect")
            row(.rules, "Safety check", "Strict after untrusted content", "prompt injection email web security protect")
            row(.rules, "Safety check", "Review model", "guard security review brain")
            row(.rules, nil, "Automatic decisions", "log history automatic approvals audit list")
            group(.rules, "Rules", "always allow never deny ask commands policy end hour today temporary suggested suggestions")
            row(.rules, "Timeout", "Request timeout", "approval timeout expire how long minutes hours")
        }
        row(.rules, nil, RiskyApprovalSetting.mark, "face id touch id fingerprint password passcode code confirm owner risky approval this device", shown: "Face ID for high-risk requests")

        page(.connections, "mcp servers tools integrations plugins apps github linear notion mail apple")
        group(.connections, "Mail accounts", "email e-mail mail mailbox inbox add address icloud gmail outlook gmx imap smtp app password sending")
        group(.connections, "Calendars", "calendar account caldav icloud fastmail nextcloud events appointments server add app password")
        group(.connections, "Apple apps", "apple data calendar reminders contacts notes mail messages health location icloud events appointments")
        group(.connections, "Services", "mcp servers tools integrations")
        row(.connections, "Mail options", "Cached mail history", "email search copy days older history keep local offline")
        row(.connections, "Mail options", "Microsoft sign-in", "email outlook exchange hotmail office 365 oauth app id client entra azure")
        group(.connections, "Routine triggers", "github linear events trigger webhook")
        page(.secrets, "passwords tokens api keys vault credentials env web search brave")
        page(.channels, "telegram slack email mail zoho messenger bot father chat phone")
        add("Telegram", .settings(.init(.channels)), "messenger bot father token chat phone channel")
        add("Slack", .settings(.init(.channels)), "messenger workspace app token chat work channel socket manifest")
        add("Email to bots", .settings(.init(.channels)), "zoho mail mailbox inbox channel imap alias")
        row(.channels, nil, "Check for new mail", "email how often minutes poll interval")
        row(.channels, nil, "Only from", "email allowed senders who may write filter", shown: "Who may write to a bot")
        row(.channels, nil, "Replies from", "email sender address answer from")

        page(.meetings, "calls notetaker recording transcript notes google meet teams zoom webex attendee")
        group(.meetings, "Joining calls", "attendee set up install service google meet teams webex notetaker")
        row(.meetings, "Joining calls", "Zoom", "keys client id secret sdk app")
        row(.meetings, "In the call", "Bot for meetings", "which notetaker assistant")
        row(.meetings, "In the call", "Name in the call", "notetaker shown participant")
        row(.meetings, "In the call", "Message when joining", "announce chat hello")
        row(.meetings, "In the call", "Waiting room timeout", "lobby waiting room minutes timeout")
        group(.meetings, "Calendars", "ics ical google outlook feed events")
        row(.meetings, "Calendars", "Join calendar meetings", "automatic auto join by itself")
        row(.meetings, "Calendars", "Which calls", "automatic auto join others alone", shown: "Auto-join filter")
        row(.meetings, "Calendars", "Calendar address", "ics ical webcal google outlook feed")
        row(.meetings, "Calendars", "Cal.com", "bookings key api video recordings")
        row(.meetings, "Transcript and notes", "Transcription", "elevenlabs scribe speech to text key")
        row(.meetings, "Transcript and notes", "Spoken language", "german english detect", shown: "Meeting language")
        row(.meetings, "Transcript and notes", "Write notes after a meeting", "summary actions automatic")
        row(.meetings, "Transcript and notes", "Note instructions", "style format instructions summary template")
        row(.meetings, "Transcript and notes", "Share transcripts with all bots", "access privacy share transcripts permission")
        if mac { row(.meetings, "On the Mac", "Offer to take notes", "detect call ask record prompt") }
        row(.meetings, "Audio recordings", "Used on the server", "storage space audio size disk", shown: "Meeting audio storage")
        row(.meetings, "Audio recordings", "Include audio in backups", "audio recordings backup size")

        page(.server, "connection host address url network version")
        page(.addresses, "second address home network tailscale public internet url host ip switch away")
        needingEverything {
            group(.server, "Software update", "new version upgrade install newest release acorn update server")
            row(.server, "Software update", "Update automatically", "auto nightly night new version upgrade server")
            row(.server, "Software update", "Nightly versions", "beta early preview test channel nightly builds")
            page(.troubleshooting, "problems help support")
            group(.troubleshooting, "Checks", "check server doctor diagnose problem health broken test repair fix node sandbox")
            group(.troubleshooting, "Diagnostics", "save log support report bug debug verbose detailed error")
            row(.troubleshooting, "Diagnostics", "Save diagnostics", "log support report bug fault text file")
            row(.troubleshooting, "Diagnostics", "Detailed log", "debug verbose requests")
            group(.troubleshooting, "Details", "version host uptime hostname system")
        }
        row(.server, nil, "Add Another Server…", "second connect account switch")
        row(.server, nil, "Sign Out…", "log out disconnect leave forget")

        page(.devices, "remove sign out phone mac paired sessions security rights limit chat only")
        needingEverything {
            group(.devices, "Add a device", "pair another qr code iphone phone connect new login code")
            row(.devices, "Add a device", "Access", "rights permissions limit chat only approve everything read restrict family shared device", shown: "New device access")
            row(.devices, nil, "Sign out unused devices", "idle old expire inactive automatic lost 30 90 days")
        }

        page(.limits, "resources ram cpu quota cgroup too much slow server protect maximum")
        row(.limits, "Default bot limits", LocalizedStringResource("Memory (RAM)", defaultValue: "Memory"), "ram gigabytes maximum out of memory killed", shown: "Memory of a bot")
        row(.limits, "Default bot limits", "Processes", "programs number maximum fork", shown: "Bot process limit")
        row(.limits, "Default bot limits", "CPU", "cpu share cores percent load", shown: "Bot CPU limit")
        row(.limits, "Default bot limits", "Disk", "storage space folder size gigabytes warning", shown: "Bot disk limit")

        page(.backup, "back up now restore export save copy download snapshot manual recovery")
        group(.backup, "Backups", "restore recover download delete list safety copy")
        row(.backup, "Automatic backups", "Schedule", "schedule daily weekly automatic nightly", shown: "Automatic backups")
        row(.backup, "Automatic backups", LocalizedStringResource("Time (clock)", defaultValue: "Time"), "schedule clock hour when night", shown: "Backup time")
        row(.backup, "Automatic backups", "Day", "schedule weekday week when", shown: "Backup day")
        row(.backup, "Automatic backups", "Keep", "how many number retention old delete", shown: "Backups to keep")
        row(.backup, "Automatic backups", "Storage limit", "limit size maximum gigabytes disk")
        group(.backup, "Offsite backups", "offsite off-site sftp ssh s3 nas storage box bucket cloud second copy remote replicate mirror")
        row(.backup, "Offsite backups", "Upload automatic backups", "offsite nightly by itself every sftp s3")
        row(.backup, "Offsite backups", "Destination", "offsite sftp ssh s3 server host folder bucket", shown: "Offsite backup destination")
        row(.backup, "Offsite backups", "Keep", "how many number retention old delete offsite", shown: "Offsite backups to keep")
        row(.backup, "Offsite backups", "Restore from offsite", "recover new server fetch copy offsite broken disk", shown: "Restore from offsite")
        row(.backup, nil, "Restore from a file", "import upload move new server migrate password acornbackup")

        page(.storage, "disk space free full usage gigabytes low size")

        page(.deleted, "trash bin undo restore bring back recover removed")
        page(.about, "version build number app info")
        if ReleaseNotes.current != nil {
            row(.about, nil, "What's New", "release notes changes news version history")
        }
        row(.about, nil, "Send Feedback", "bug problem report idea wish contact support help")
        if UsageNumbers.shared.isAvailable {
            row(.about, nil, "Share anonymous usage data", "telemetry analytics statistics tracking privacy usage")
        }
        if mac {
            group(.about, "Software update", "upgrade new version release download app")
            row(.about, "Software update", "Check automatically", "automatic update check version every hour")
            row(.about, "Software update", "Nightly versions on this Mac", "beta early preview test channel nightly builds")
        }
        row(.agents, "Model prices", "Update daily", "cost usage list models.dev update daily")

        func bot(_ s: BotSettingsSection, _ title: LocalizedStringResource, _ words: LocalizedStringResource) {
            add(title, .bot(s), words)
        }
        func botRow(_ s: BotSettingsSection, _ title: LocalizedStringResource, _ words: LocalizedStringResource) {
            add(title, .bot(s, row: title.text), words)
        }
        bot(.profile, "Bot profile", "avatar picture shape tangram blob colour color role handle rename")
        bot(.profile, "Bot notifications", "mute silence alerts")
        bot(.profile, "Bot voice", "speak elevenlabs")
        bot(.brain, "Bot brain", "brain llm effort provider claude codex gpt sonnet opus thinking")
        bot(.brain, "Bot spending limit", "money cost budget usage dollars month maximum cap stop")
        bot(.instructions, "Bot instructions", "prompt personality rules history versions restore compare system prompt")
        bot(.memory, "Memory of a bot", "remember forget facts knowledge notes reach pinned")
        bot(.memory, "Memories from another assistant", "import chatgpt claude gemini move switch paste export knows about me")
        botRow(.chief, "Chief of Staff", "open work promises brief morning interruptions quiet hours budget assistant to do")
        botRow(.chief, "Open work list", "tasks promises to do commitments")
        botRow(.chief, "Morning brief", "daily summary time day calendar")
        botRow(.chief, "Daily interruptions", "budget how many notify disturb messages")
        botRow(.chief, "Quiet hours", "night sleep silence do not disturb")
        bot(.routines, "Bot routines", "schedule cron daily automatic trigger")
        bot(.access, "Bot access", "access connections mcp tools integrations permissions abilities allow")
        bot(.access, "Bot mail accounts", "email mailbox inbox read send access")
        bot(.access, "Bot Apple data", "calendar reminders contacts mail notes")
        bot(.access, "Bot secrets", "passwords tokens keys")
        bot(.access, "Bot abilities", "shell terminal network web manage bots abilities computer screen mouse")
        bot(.access, "Bot allowed websites", "internet only these sites allow list domains hosts block proxy firewall browse")
        bot(.access, "Bot resource limits", "memory ram cpu processor processes disk own")
        bot(.permissions, "Bot approval level", "approvals autonomous balanced careful permissions rules")
        #if os(macOS)
        if mac {
            // As the page writes them: without the dots.
            for (menu, title) in AppMenu.allCases.flatMap({ m in m.shortcuts.map { (m, $0.plainTitle) } }) {
                list.append(SettingsEntry(title: title, place: .settings(.init(.shortcuts, group: menu.title, row: title)), words: "shortcut key"))
            }
        }
        #endif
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

    /// The title with the letters that were typed marked in it.
    static func marked(_ title: String, _ query: String) -> AttributedString {
        var text = AttributedString(title)
        for term in query.split(whereSeparator: { !$0.isLetter && !$0.isNumber }) {
            guard let r = title.range(of: term, options: [.caseInsensitive, .diacriticInsensitive]), let found = Range(r, in: text) else { continue }
            text[found].backgroundColor = AcornColor.accent.opacity(0.3)
        }
        return text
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
