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
            AppleKindInfo(title: String(localized: "Calendar"), symbol: "calendar", tint: AcornColor.rust,
                          can: [String(localized: "See your events and find free time"), String(localized: "Add, move and change events")],
                          asks: String(localized: "It asks you before it adds or changes something, and always before it deletes."),
                          examples: [String(localized: "What is on tomorrow?"), String(localized: "Find an hour for sport this week and put it in my calendar.")])
        case .reminders:
            AppleKindInfo(title: String(localized: "Reminders"), symbol: "checklist", tint: AcornColor.amber,
                          can: [String(localized: "See your lists and what is due"), String(localized: "Add, change and tick off reminders")],
                          asks: String(localized: "It asks you before it adds or changes something, and always before it deletes."),
                          examples: [String(localized: "What is overdue?"), String(localized: "Remind me on Friday at 9 to call the bank.")])
        case .contacts:
            AppleKindInfo(title: String(localized: "Contacts"), symbol: "person.crop.circle", tint: AcornColor.sky,
                          can: [String(localized: "Look up numbers, addresses and birthdays"), String(localized: "Add and change contacts")],
                          asks: String(localized: "It asks you before it adds or changes something. It cannot delete contacts."),
                          examples: [String(localized: "What is Mila's number?"), String(localized: "Whose birthday is next?")])
        case .notes:
            AppleKindInfo(title: String(localized: "Notes"), symbol: "note.text", tint: AcornColor.amber,
                          can: [String(localized: "Search and read your notes"), String(localized: "Add new notes")],
                          asks: String(localized: "It asks you before it adds a note. It cannot change or delete notes, and it cannot open locked ones."),
                          examples: [String(localized: "Find my packing list."), String(localized: "Save this summary as a note.")])
        case .mail:
            AppleKindInfo(title: String(localized: "Mail"), symbol: "envelope", tint: AcornColor.sky,
                          can: [String(localized: "Search and read the mail in the Mail app"), String(localized: "Write and send mail from your account")],
                          asks: String(localized: "It never sends on its own: you see the recipients and the whole text first, each time."),
                          examples: [String(localized: "Which mails still need an answer?"), String(localized: "Find the last invoice and tell me what is due.")])
        case .messages:
            AppleKindInfo(title: String(localized: "Messages"), symbol: "message", tint: AcornColor.moss,
                          can: [String(localized: "Search and read your chats"), String(localized: "Write and send messages as you")],
                          asks: String(localized: "It never sends on its own: you see the recipient and the whole text first, each time."),
                          examples: [String(localized: "Did anyone write that I did not answer?"), String(localized: "Tell Mila I am ten minutes late.")])
        case .location:
            AppleKindInfo(title: String(localized: "Location"), symbol: "location", tint: AcornColor.sky,
                          can: [String(localized: "See where you are at the moment it asks"), String(localized: "No history, and nothing in the background")],
                          asks: String(localized: "It can only look. There is nothing to change."),
                          examples: [String(localized: "What is a good café near me?"), String(localized: "How long do I need to the station?")])
        case .health:
            AppleKindInfo(title: String(localized: "Health"), symbol: "heart", tint: AcornColor.rust,
                          can: [String(localized: "See steps, sleep, workouts, heart rate and weight, day by day")],
                          asks: String(localized: "It can only look. There is nothing to change."),
                          examples: [String(localized: "How did I sleep this week?"), String(localized: "Did I move more than last week?")])
        }
    }
}

private enum ThisDevice {
    #if os(macOS)
    static let name = String(localized: "this Mac"), system = "macOS"
    #else
    static let name = String(localized: "this \(AuthKind.device)"), system = AuthKind.device
    #endif
}

extension AppleKindState {
    /// One line under the kind's name.
    var line: String {
        guard on else { return String(localized: "Off") }
        switch permission {
        case .granted, .asked: return String(localized: "On")
        case .limited: return String(localized: "On, only for the contacts you chose")
        case .notAsked: return String(localized: "Not finished: \(ThisDevice.system) has not asked you yet")
        case .denied: return String(localized: "Not working: \(ThisDevice.system) does not let Acorn read it")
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
            SettingsGroup(String(localized: "Last requests here")) {
                ForEach(Array(recent.prefix(6).enumerated()), id: \.element.id) { i, use in
                    if i > 0 { RowDivider(inset: 52) }
                    SettingsRow(icon: AppleKindInfo.of(use.kind).symbol, iconTint: use.failed ? AcornColor.rust : AcornColor.inkSecondary, title: "\(use.botName): \(use.action.afterOtherWords)",
                                subtitle: use.date.formatted(date: .omitted, time: .shortened) + (use.failed ? " · " + String(localized: "did not work") : ""))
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
    private static let settingsButton = ThisDevice.system == "macOS" ? String(localized: "Open System Settings") : String(localized: "Open Settings")
    private static let openStep = String(localized: "Tap **Open Settings**. If you do not see Acorn's page, tap **Apps**, then **Acorn**.")

    var body: some View {
        SheetScaffold(info.title, size: CGSize(width: 500, height: 460), cancelTitle: broken || state.works ? String(localized: "Close") : String(localized: "Cancel"), confirm: confirm) {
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
            .animation(Motion.standard, value: broken)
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
        return SheetConfirm(working ? String(localized: "Waiting…") : state.works || !offered ? String(localized: "Save") : String(localized: "Turn On"), disabled: working) { Task { await turnOn() } }
    }

    private func turnOn() async {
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
        guard offered, let host else { dismiss(); return }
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
                Text(AppleKind.onPhone.contains(kind) && !AppleKind.onMac.contains(kind) ? "\(info.title) comes from an iPhone. Turn it on there, in Settings › Connections."
                    : "\(info.title) comes from another device. Turn it on there, in Settings › Connections.")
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
        case .calendar: String(localized: "Next, \(ThisDevice.system) asks for access. Choose Allow Full Access: with less, a bot sees nothing.")
        case .contacts, .reminders: String(localized: "Next, \(ThisDevice.system) asks for access. Choose Allow.")
        case .location: String(localized: "Next, your \(AuthKind.device) asks for your location. Choose Allow While Using App.")
        case .health: String(localized: "Next, Health shows a list. Turn on what your bots may see. You can change it later in the Health app.")
        case .mail, .messages, .notes:
            state.permission.canRead
                ? kind == .notes ? String(localized: "macOS may ask whether Acorn can control \(info.title). That is only for adding notes. Choose Allow.")
                    : String(localized: "macOS may ask whether Acorn can control \(info.title). That is only for sending. Choose Allow.")
                : String(localized: "macOS needs one switch from you for this. The next page shows where it is.")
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
            SettingsGroup(footer: String(localized: "This page notices the change by itself.")) {
                ForEach(Array(steps.enumerated()), id: \.offset) { i, step in
                    if i > 0 { RowDivider(inset: 46) }
                    HStack(alignment: .firstTextBaseline, spacing: 12) {
                        Text("\(i + 1)").font(.acornCallout.weight(.semibold)).foregroundStyle(AcornColor.accent).frame(width: textScaled(20))
                        Text(markdown: step).font(.acornBody).foregroundStyle(AcornColor.ink).fixedSize(horizontal: false, vertical: true)
                        Spacer(minLength: 0)
                    }
                    .groupRow(vertical: 9)
                    .accessibilityElement(children: .combine)
                }
            }
        }
    }

    private var why: String {
        if noSend {
            return kind == .notes ? String(localized: "Bots can read \(info.title). To add notes, Acorn must also be allowed to control this app.")
                : String(localized: "Bots can read \(info.title). To send, Acorn must also be allowed to control this app.")
        }
        return switch kind {
        case .mail, .messages, .notes: String(localized: "macOS keeps \(info.title) behind Full Disk Access. Acorn uses it only for the kinds you turn on here.")
        case .health: String(localized: "This \(AuthKind.device) or this version of Acorn cannot read Health.")
        default: String(localized: "\(ThisDevice.system) asks only once, so Acorn cannot ask again. You can allow it in the settings.")
        }
    }

    private var steps: [String] {
        #if os(macOS)
        if noSend { return [String(localized: "Click **Open System Settings** below."), String(localized: "Under **Acorn**, turn on **\(info.title)**.")] }
        return switch kind {
        case .mail, .messages, .notes: [String(localized: "Click **Open System Settings** below."), String(localized: "Find **Acorn** in the list and turn it on. If it is not there, click + and choose Acorn in Applications."), String(localized: "If macOS says Acorn must quit, choose **Quit & Reopen**.")]
        case .calendar, .reminders: [String(localized: "Click **Open System Settings** below."), String(localized: "Next to **Acorn**, choose **Full Access**."), String(localized: "If this page does not change, quit Acorn and open it again.")]
        default: [String(localized: "Click **Open System Settings** below."), String(localized: "Turn on **Acorn**.")]
        }
        #else
        return switch kind {
        case .calendar: [Self.openStep, String(localized: "Tap **Calendars** and choose **Full Access**.")]
        case .reminders: [Self.openStep, String(localized: "Turn on **Reminders**.")]
        case .contacts: [Self.openStep, String(localized: "Tap **Contacts** and choose **Full Access**.")]
        case .location: [Self.openStep, String(localized: "Tap **Location** and choose **While Using the App**.")]
        default: [String(localized: "Open the **Health** app."), String(localized: "Tap your picture, then **Apps**, then **Acorn**.")]
        }
        #endif
    }

    @ViewBuilder private var botsGroup: some View {
        if store.bots.isEmpty {
            Text("You have no bots yet. Turn this on now and choose the bot later.").font(.acornCallout).foregroundStyle(AcornColor.inkSecondary)
        } else if !broken {
            BotSwitches(title: String(localized: "Which bots?"), note: store.chosenNote(chosen), showsAll: store.bots.count > 1) { bot in
                Toggle(bot?.name ?? String(localized: "All bots"), isOn: Binding(get: { bot.map { chosen.contains($0.id) } ?? (store.share(of: chosen) == .all) }, set: { on in
                    let ids = bot.map { [$0.id] } ?? store.bots.map(\.id)
                    if on { chosen.formUnion(ids) } else { chosen.subtract(ids) }
                }))
                .labelsHidden().toggleStyle(.switch).tint(AcornColor.moss)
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

    var body: some View {
        let ready = AppleKind.allCases.filter { mine.contains($0) && !(store.apple?.devices(with: $0).isEmpty ?? true) }
        let lines = ready.isEmpty ? [] : ready.count == 1 ? AppleKindInfo.of(ready[0]).examples : ready.prefix(4).map { AppleKindInfo.of($0).examples[0] }
        if !lines.isEmpty {
            SettingsGroup(String(localized: "Try asking"), footer: String(localized: "Puts the words into the message box. You send them.")) {
                ForEach(Array(lines.enumerated()), id: \.element) { i, line in
                    if i > 0 { RowDivider() }
                    Button { ask(line) } label: {
                        HStack {
                            Text(line).font(.acornBody).foregroundStyle(AcornColor.ink).multilineTextAlignment(.leading)
                            Spacer(minLength: Space.s)
                            Image(systemName: "arrow.up.left").font(.system(size: 11, weight: .semibold)).foregroundStyle(AcornColor.inkTertiary)
                        }
                        .groupRow(vertical: Space.s + 2)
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
