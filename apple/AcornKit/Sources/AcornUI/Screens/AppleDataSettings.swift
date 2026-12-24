import SwiftUI

/// Words and pictures for a kind of Apple data, in one place.
struct AppleKindInfo {
    var title: String
    var symbol: String
    var tint: Color
    /// What a bot can do with it, one line each.
    var can: [String]
    /// What always needs the person's OK.
    var asks: String
    /// Things to say to a bot.
    var examples: [String]

    static func of(_ kind: AppleKind) -> AppleKindInfo {
        switch kind {
        case .calendar:
            AppleKindInfo(title: "Calendar", symbol: "calendar", tint: AcornColor.rust,
                          can: ["See your events and find free time", "Add, move and change events"],
                          asks: "It asks you before it adds or changes something, and always before it deletes.",
                          examples: ["What is on tomorrow?", "Find an hour for sport this week and put it in my calendar."])
        case .reminders:
            AppleKindInfo(title: "Reminders", symbol: "checklist", tint: AcornColor.amber,
                          can: ["See your lists and what is due", "Add, change and tick off reminders"],
                          asks: "It asks you before it adds or changes something, and always before it deletes.",
                          examples: ["What is overdue?", "Remind me on Friday at 9 to call the bank."])
        case .contacts:
            AppleKindInfo(title: "Contacts", symbol: "person.crop.circle", tint: AcornColor.sky,
                          can: ["Look up numbers, addresses and birthdays", "Add and change contacts"],
                          asks: "It asks you before it adds or changes something. It cannot delete contacts.",
                          examples: ["What is Mila's number?", "Whose birthday is next?"])
        case .notes:
            AppleKindInfo(title: "Notes", symbol: "note.text", tint: AcornColor.amber,
                          can: ["Search and read your notes", "Add new notes"],
                          asks: "It asks you before it adds a note. It cannot change or delete notes, and it cannot open locked ones.",
                          examples: ["Find my packing list.", "Save this summary as a note."])
        case .mail:
            AppleKindInfo(title: "Mail", symbol: "envelope", tint: AcornColor.sky,
                          can: ["Search and read the mail in the Mail app", "Write and send mail from your account"],
                          asks: "It never sends on its own: you see the recipients and the whole text first, each time.",
                          examples: ["Which mails still need an answer?", "Find the last invoice and tell me what is due."])
        case .messages:
            AppleKindInfo(title: "Messages", symbol: "message", tint: AcornColor.moss,
                          can: ["Search and read your chats", "Write and send messages as you"],
                          asks: "It never sends on its own: you see the recipient and the whole text first, each time.",
                          examples: ["Did anyone write that I did not answer?", "Tell Mila I am ten minutes late."])
        case .location:
            AppleKindInfo(title: "Location", symbol: "location", tint: AcornColor.sky,
                          can: ["See where you are at the moment it asks", "No history, and nothing in the background"],
                          asks: "It can only look. There is nothing to change.",
                          examples: ["What is a good café near me?", "How long do I need to the station?"])
        case .health:
            AppleKindInfo(title: "Health", symbol: "heart", tint: AcornColor.rust,
                          can: ["See steps, sleep, workouts, heart rate and weight, day by day"],
                          asks: "It can only look. There is nothing to change.",
                          examples: ["How did I sleep this week?", "Did I move more than last week?"])
        }
    }
}

private enum ThisDevice {
    #if os(macOS)
    static let name = "this Mac", system = "macOS"
    #else
    static let name = "this \(AuthKind.device)", system = AuthKind.device
    #endif
}

extension AppleKindState {
    /// One line under the kind's name.
    var line: String {
        guard on else { return "Off" }
        switch permission {
        case .granted, .asked: return "On"
        case .limited: return "On, only for the contacts you chose"
        case .notAsked: return "Not finished: \(ThisDevice.system) has not asked you yet"
        case .denied: return "Not working: \(ThisDevice.system) does not let Acorn read it"
        }
    }
}

/// Which kind the sheet is about, and for which bot it was opened.
struct AppleKindRequest: Identifiable, Hashable {
    var kind: AppleKind
    var botId: String?
    var id: String { kind.rawValue + (botId ?? "") }
}

/// What bots asked this device for lately.
struct AppleRecentGroup: View {
    @Environment(AcornStore.self) private var store

    var body: some View {
        if let recent = store.appleHost?.recent, !recent.isEmpty {
            SettingsGroup("Last requests here") {
                ForEach(Array(recent.prefix(6).enumerated()), id: \.element.id) { i, use in
                    if i > 0 { RowDivider(inset: 52) }
                    SettingsRow(icon: AppleKindInfo.of(use.kind).symbol, iconTint: use.failed ? AcornColor.rust : AcornColor.inkSecondary, title: "\(use.botName): \(use.action.lowercasedFirst)",
                                subtitle: use.date.formatted(date: .omitted, time: .shortened) + (use.failed ? " · did not work" : ""))
                }
            }
        }
    }
}

// MARK: - Turn on

/// Explains a kind, lets the user choose the bots, then asks the system.
/// The same sheet repairs a permission that is missing.
struct AppleTurnOnSheet: View {
    var kind: AppleKind
    var botId: String?
    @Environment(AcornStore.self) private var store
    @Environment(\.dismiss) private var dismiss
    @State private var chosen: Set<String> = []
    @State private var working = false
    @State private var error: AcornError?

    private var info: AppleKindInfo { .of(kind) }
    private var host: (any AppleDataHost)? { store.appleHost }
    /// This device can share the kind. Else only the bots are chosen here.
    private var offered: Bool { host?.kinds.contains(kind) == true }
    private var state: AppleKindState { !offered ? AppleKindState(on: false, permission: .notAsked) : host?.report[kind] ?? AppleKindState(on: false, permission: .notAsked) }
    /// Reading works, but the Mac's second switch (Automation) is off.
    private var noSend: Bool { state.works && host?.sendPermission(kind) == .denied }
    /// Not while the system's own question is on the screen: until the answer
    /// is there, nothing is missing.
    private var broken: Bool { !working && (state.on && !state.permission.canRead || noSend) }
    private static let settingsButton = ThisDevice.system == "macOS" ? "Open System Settings" : "Open Settings"
    private static let openStep = "Tap **Open Settings**. If you do not see Acorn's page, tap **Apps**, then **Acorn**."

    var body: some View {
        SheetScaffold(info.title, size: CGSize(width: 500, height: 460), cancelTitle: broken || state.works ? "Close" : "Cancel", confirm: confirm) {
            ScrollView {
                VStack(alignment: .leading, spacing: 20) {
                    if broken { repair } else { explanation }
                    if let error { ErrorMessageView(error) }
                    botsGroup
                    if state.on {
                        Button("Stop Sharing from \(ThisDevice.name.capitalizedFirst)") { host?.turnOff(kind); dismiss() }
                            .buttonStyle(.acornSecondary(small: true, tint: AcornColor.rust))
                            .accessibilityIdentifier("apple.stop")
                    }
                }
                .padding(20)
            }
            .background(AcornColor.canvas)
            .animation(Motion.gentle(Motion.standard), value: broken)
        }
        .onAppear {
            chosen = Set(store.bots.filter { store.apple?.kinds(of: $0.id).contains(kind) == true }.map(\.id))
            if let botId { chosen.insert(botId) } else if chosen.isEmpty, store.bots.count == 1, let only = store.bots.first { chosen = [only.id] }
        }
        #if os(iOS)
        .presentationDetents([.large])
        #endif
    }

    private var confirm: SheetConfirm {
        if broken { return SheetConfirm(Self.settingsButton, disabled: working) { host?.openSystemSettings(kind) } }
        return SheetConfirm(working ? "Waiting…" : state.works || !offered ? "Save" : "Turn On", disabled: working) { Task { await turnOn() } }
    }

    private func turnOn() async {
        guard let host else { return }
        working = true
        error = nil
        defer { working = false }
        do {
            for bot in store.bots {
                let now = store.apple?.kinds(of: bot.id) ?? [], want = chosen.contains(bot.id)
                guard now.contains(kind) != want else { continue }
                try await store.setAppleKinds(want ? now.union([kind]) : now.subtracting([kind]), bot: bot.id)
            }
        } catch {
            self.error = AcornError.from(error)
            return
        }
        guard offered else { dismiss(); return }
        let answer = await host.turnOn(kind)
        if answer.canRead {
            Haptics.success()
            dismiss()
        } else { Haptics.warning() }
    }

    private var explanation: some View {
        VStack(alignment: .leading, spacing: 14) {
            HStack(alignment: .top, spacing: 12) {
                IconTile(symbol: info.symbol, tint: info.tint)
                VStack(alignment: .leading, spacing: 6) {
                    Text("The bots you choose can:").font(.acornHeadline).foregroundStyle(AcornColor.ink)
                    ForEach(info.can, id: \.self) { line in
                        Label { Text(line) } icon: { Image(systemName: "checkmark").font(.system(size: 10, weight: .bold)).foregroundStyle(AcornColor.moss) }
                    }
                    .font(.acornCallout).foregroundStyle(AcornColor.ink)
                    Text(info.asks).font(.acornCallout).foregroundStyle(AcornColor.inkSecondary).fixedSize(horizontal: false, vertical: true)
                }
            }
            if !offered {
                AccessStateLine(state: store.state(of: .apple(kind)))
                Text("\(info.title) comes from \(AppleKind.onPhone.contains(kind) && !AppleKind.onMac.contains(kind) ? "an iPhone" : "another device"). Turn it on there, in Settings › Connections.")
                    .font(.acornCallout).foregroundStyle(AcornColor.inkSecondary).fixedSize(horizontal: false, vertical: true)
            } else if !state.works, let next = nextStep {
                HStack(alignment: .top, spacing: 8) {
                    Image(systemName: "hand.point.right").foregroundStyle(AcornColor.accent)
                    Text(next).fixedSize(horizontal: false, vertical: true)
                }
                .font(.acornCallout).foregroundStyle(AcornColor.ink)
                .accessibilityElement(children: .combine)
            }
        }
    }

    /// What the system shows after "Turn On".
    private var nextStep: String? {
        switch kind {
        case .calendar: "Next, \(ThisDevice.system) asks for access. Choose Allow Full Access: with less, a bot sees nothing."
        case .contacts, .reminders: "Next, \(ThisDevice.system) asks for access. Choose Allow."
        case .location: "Next, your \(AuthKind.device) asks for your location. Choose Allow While Using App."
        case .health: "Next, Health shows a list. Turn on what your bots may see. You can change it later in the Health app."
        case .mail, .messages, .notes:
            state.permission.canRead
                ? "macOS may ask whether Acorn can control \(info.title). That is only for \(kind == .notes ? "adding notes" : "sending"). Choose Allow."
                : "macOS needs one switch from you for this. The next page shows where it is."
        }
    }

    private var repair: some View {
        VStack(alignment: .leading, spacing: 14) {
            HStack(alignment: .top, spacing: 12) {
                IconTile(symbol: "lock", tint: AcornColor.rust)
                VStack(alignment: .leading, spacing: 4) {
                    Text("One switch is missing").font(.acornHeadline).foregroundStyle(AcornColor.ink)
                    Text(why).font(.acornCallout).foregroundStyle(AcornColor.inkSecondary).fixedSize(horizontal: false, vertical: true)
                }
            }
            SettingsGroup(footer: "This page notices the change by itself.") {
                ForEach(Array(steps.enumerated()), id: \.offset) { i, step in
                    if i > 0 { RowDivider(inset: 46) }
                    HStack(alignment: .firstTextBaseline, spacing: 12) {
                        Text("\(i + 1)").font(.acornCallout.weight(.semibold)).foregroundStyle(AcornColor.accent).frame(width: textScaled(20))
                        Text(LocalizedStringKey(step)).font(.acornBody).foregroundStyle(AcornColor.ink).fixedSize(horizontal: false, vertical: true)
                        Spacer(minLength: 0)
                    }
                    .padding(.horizontal, Space.m).padding(.vertical, 9)
                    .accessibilityElement(children: .combine)
                }
            }
        }
    }

    private var why: String {
        if noSend { return "Bots can read \(info.title). To \(kind == .notes ? "add notes" : "send"), Acorn must also be allowed to control the app \(info.title)." }
        return switch kind {
        case .mail, .messages, .notes: "macOS keeps \(info.title) behind Full Disk Access. Acorn uses it only for the kinds you turn on here."
        case .health: "This \(AuthKind.device) or this version of Acorn cannot read Health."
        default: "\(ThisDevice.system == "macOS" ? "macOS" : "Your \(AuthKind.device)") asks only once, so Acorn cannot ask again. You can allow it in the settings."
        }
    }

    private var steps: [String] {
        #if os(macOS)
        if noSend { return ["Click **Open System Settings** below.", "Under **Acorn**, turn on **\(info.title)**."] }
        return switch kind {
        case .mail, .messages, .notes: ["Click **Open System Settings** below.", "Find **Acorn** in the list and turn it on. If it is not there, click + and choose Acorn in Applications.", "If macOS says Acorn must quit, choose **Quit & Reopen**."]
        case .calendar, .reminders: ["Click **Open System Settings** below.", "Next to **Acorn**, choose **Full Access**.", "If this page does not change, quit Acorn and open it again."]
        default: ["Click **Open System Settings** below.", "Turn on **Acorn**."]
        }
        #else
        return switch kind {
        case .calendar: [Self.openStep, "Tap **Calendars** and choose **Full Access**."]
        case .reminders: [Self.openStep, "Turn on **Reminders**."]
        case .contacts: [Self.openStep, "Tap **Contacts** and choose **Full Access**."]
        case .location: [Self.openStep, "Tap **Location** and choose **While Using the App**."]
        default: ["Open the **Health** app.", "Tap your picture, then **Apps**, then **Acorn**."]
        }
        #endif
    }

    @ViewBuilder private var botsGroup: some View {
        if store.bots.isEmpty {
            Text("You have no bots yet. Turn this on now and choose the bot later.").font(.acornCallout).foregroundStyle(AcornColor.inkSecondary)
        } else if !broken {
            SettingsGroup("Which bots?") {
                ForEach(Array(store.bots.enumerated()), id: \.element.id) { i, bot in
                    if i > 0 { RowDivider(inset: 52) }
                    HStack(spacing: Space.m) {
                        BlobView(avatar: bot.avatar, animated: false).frame(width: 28, height: 28)
                        Text(bot.name).font(.acornBody).foregroundStyle(AcornColor.ink)
                        Spacer(minLength: Space.s)
                        Toggle(bot.name, isOn: Binding(get: { chosen.contains(bot.id) }, set: { if $0 { chosen.insert(bot.id) } else { chosen.remove(bot.id) } }))
                            .labelsHidden().toggleStyle(.switch).tint(AcornColor.moss)
                    }
                    .padding(.horizontal, Space.m).padding(.vertical, 7)
                }
            }
        }
    }
}

// MARK: - One bot

/// Things to ask a bot that may use Apple apps.
struct AppleExamples: View {
    var bot: Bot
    @Environment(AppModel.self) private var app
    @Environment(AcornStore.self) private var store
    @Environment(\.dismiss) private var dismiss

    private var mine: Set<AppleKind> { store.apple?.kinds(of: bot.id) ?? [] }

    var body: some View { examples }

    @ViewBuilder private var examples: some View {
        let ready = AppleKind.allCases.filter { mine.contains($0) && !(store.apple?.devices(with: $0).isEmpty ?? true) }
        let lines = ready.isEmpty ? [] : ready.count == 1 ? AppleKindInfo.of(ready[0]).examples : ready.prefix(4).map { AppleKindInfo.of($0).examples[0] }
        if !lines.isEmpty {
            SettingsGroup("Try asking", footer: "Puts the words into the message box. You send them.") {
                ForEach(Array(lines.enumerated()), id: \.element) { i, line in
                    if i > 0 { RowDivider() }
                    Button { ask(line) } label: {
                        HStack {
                            Text(line).font(.acornBody).foregroundStyle(AcornColor.ink).multilineTextAlignment(.leading)
                            Spacer(minLength: Space.s)
                            Image(systemName: "arrow.up.left").font(.system(size: 11, weight: .semibold)).foregroundStyle(AcornColor.inkTertiary)
                        }
                        .padding(.horizontal, Space.m).padding(.vertical, Space.s + 2)
                        .contentShape(Rectangle())
                    }
                    .buttonStyle(.acornRow)
                }
            }
        }
    }

    private func ask(_ line: String) {
        app.open(bot: bot.id)
        app.composerTypeAhead = line
        app.composerFocusToken += 1
        app.botSettings = nil
        dismiss()
    }
}

// MARK: - Approval

extension ApprovalRequest {
    /// A mail or message that goes out in the user's name.
    var isOutgoingText: Bool { kind == "apple" && (tool == "mail_send" || tool == "message_send") }
    /// Older servers send no list; then "Always allow" is offered as before.
    var offersAlways: Bool { options.isEmpty || options.contains { $0.id == ApprovalDecision.allowAlways.rawValue } }
}

/// What a request about Apple data will do. For a mail or message: who gets
/// it and all of its text, never cut.
struct AppleRequestPreview: View {
    var request: ApprovalRequest

    private struct Outgoing { var lines: [(String, String)]; var text: String }

    private var outgoing: Outgoing? {
        guard request.isOutgoingText, let input = request.input, let text = input["text"]?.stringValue else { return nil }
        func list(_ key: String) -> String {
            if case .array(let a)? = input[key] { return a.compactMap(\.stringValue).joined(separator: ", ") }
            return input[key]?.stringValue ?? ""
        }
        let lines = [("To", list("to")), ("Cc", list("cc")), ("Bcc", list("bcc")), ("From", list("from")), ("Subject", list("subject"))].filter { !$0.1.isEmpty }
        return Outgoing(lines: lines, text: text)
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            if let o = outgoing {
                ForEach(o.lines, id: \.0) { line in
                    HStack(alignment: .firstTextBaseline, spacing: 8) {
                        Text(line.0).font(.acornCaption).foregroundStyle(AcornColor.inkSecondary).frame(width: textScaled(48), alignment: .leading)
                        Text(line.1).font(.acornCallout.weight(.medium)).foregroundStyle(AcornColor.ink).textSelection(.enabled).fixedSize(horizontal: false, vertical: true)
                    }
                    .accessibilityElement(children: .combine)
                }
                Divider()
                Text(o.text).font(.acornBody).foregroundStyle(AcornColor.ink).textSelection(.enabled).fixedSize(horizontal: false, vertical: true)
                // Beside the buttons, the first lines of a long text are out of sight.
                if o.text.count > 300, let to = o.lines.first(where: { $0.0 == "To" })?.1 {
                    Divider()
                    Label("Goes to \(to)", systemImage: "paperplane").font(.acornCaption.weight(.medium)).foregroundStyle(AcornColor.inkSecondary).fixedSize(horizontal: false, vertical: true)
                }
            } else {
                Text(request.preview ?? "").font(.acornCallout).foregroundStyle(AcornColor.ink).textSelection(.enabled).fixedSize(horizontal: false, vertical: true)
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .padding(12)
        .background(AcornColor.sunken, in: RoundedRectangle(cornerRadius: Radius.m, style: .continuous))
    }
}
