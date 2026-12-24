import SwiftUI

/// Bot Settings › Chief of Staff: the switch, the list of open work, when it
/// may speak, and what it has learned from the user.
struct BotChiefSection: View {
    var bot: Bot
    @Environment(AcornStore.self) private var store
    @Environment(AppModel.self) private var app
    @State private var error: AcornError?
    @State private var editing: WorkDraft?
    @State private var showsClosed = false
    @State private var showsTold = false

    private var page: ChiefPage? { store.chiefs[bot.id] }

    var body: some View {
        VStack(alignment: .leading, spacing: 22) {
            if let page {
                switchGroup(page.settings)
                if (page.settings.on || !page.work.open.isEmpty) && page.settings.hasWorkList { workGroup(page) }
                if page.settings.on {
                    timesGroup(page.settings)
                    if !page.told.isEmpty { toldGroup(page.told) }
                    lessonsGroup(page.settings.lessons)
                }
            } else if error == nil {
                SkeletonRows(count: 4)
            }
            if let error { ErrorMessageView(error) }
        }
        .task(id: bot.id) { await run { try await store.refreshChief(bot.id) } }
        .sheet(item: $editing) { WorkSheet(botId: bot.id, draft: $0) }
    }

    private func run(_ work: () async throws -> Void) async {
        do {
            try await work()
            error = nil
        } catch {
            let e = AcornError.from(error)
            if e.code != "cancelled" { self.error = e }
        }
    }

    private func set(_ patch: ChiefPatch) { Task { await run { try await store.setChief(bot.id, patch) } } }

    // MARK: Switch

    private func switchGroup(_ s: ChiefOfStaff) -> some View {
        let footer = s.hasWorkList
            ? "\(bot.name) reads your new mail and your calendar, keeps the list of your open work, writes one brief each morning, and interrupts only for what cannot wait. It never sends, deletes or pays without your yes."
            : "\(bot.name) reads your new mail and your calendar, writes one brief each morning, and interrupts only for what cannot wait. It never sends, deletes or pays without your yes."
        return SettingsGroup(footer: footer) {
            SettingsRow(icon: "briefcase", iconTint: AcornColor.moss, title: "Chief of staff", subtitle: s.on ? "On" : "Off") {
                Toggle("Chief of staff", isOn: Binding(get: { s.on }, set: { set(ChiefPatch(on: $0)) }))
                    .labelsHidden().toggleStyle(.switch).tint(AcornColor.moss)
            }
            if s.on {
                RowDivider(inset: 52)
                SettingsRow(icon: "checklist", iconTint: AcornColor.moss, title: "Open work list", subtitle: s.hasWorkList ? "On" : "Off") {
                    Toggle("Open work list", isOn: Binding(get: { s.hasWorkList }, set: { set(ChiefPatch(workList: $0)) }))
                        .labelsHidden().toggleStyle(.switch).tint(AcornColor.moss)
                }
            }
            if s.on, s.mail == 0 {
                RowDivider(inset: 52)
                missing("envelope", "No mail account", "Without mail it sees only what you tell it.") { app.botSettings = .init(botId: bot.id, section: .connections) }
            }
            if s.on, !s.calendar {
                RowDivider(inset: 52)
                missing("calendar", "No calendar", "It does not know your dates.") { app.botSettings = .init(botId: bot.id, section: .apple) }
            }
        }
    }

    private func missing(_ icon: String, _ title: String, _ text: String, action: @escaping () -> Void) -> some View {
        SettingsRow(icon: icon, iconTint: AcornColor.amber, title: title, subtitle: text) {
            Button("Choose…", action: action).buttonStyle(.acornSecondary(small: true)).accessibilityLabel("Choose for \(title)")
        }
    }

    // MARK: Open work

    private func workGroup(_ page: ChiefPage) -> some View {
        VStack(alignment: .leading, spacing: 10) {
            SettingsGroup("Open work", footer: page.work.open.isEmpty ? nil : "It fills by itself from your mail and your chat. Tick off what is done.") {
                if page.work.open.isEmpty {
                    Text("Nothing is open.").font(.acornCallout).foregroundStyle(AcornColor.inkSecondary).padding(12)
                }
                ForEach(page.work.open) { w in
                    WorkRow(work: w, onDone: { change(w, .done) }, onEdit: { editing = WorkDraft(w) }, onDrop: { change(w, .dropped) }, onDelete: { delete(w) })
                    RowDivider(inset: 44)
                }
                AddRow("Add Open Work") { editing = WorkDraft() }
            }
            if !page.work.closed.isEmpty {
                fold("\(page.work.closed.count) closed in the last 30 days", open: $showsClosed)
                if showsClosed {
                    SettingsGroup {
                        ForEach(Array(page.work.closed.enumerated()), id: \.element.id) { i, w in
                            if i > 0 { RowDivider(inset: 44) }
                            WorkRow(work: w, onDone: { change(w, .open) }, onEdit: nil, onDrop: nil, onDelete: { delete(w) })
                        }
                    }
                    .transition(.reveal)
                }
            }
        }
        .animation(Motion.standard, value: page.work.open.map(\.id))
    }

    private func change(_ w: WorkItem, _ state: OpenWorkState) {
        Haptics.success()
        Task { await run { try await store.saveWork(bot.id, id: w.id, WorkInput(state: state)) } }
    }

    private func delete(_ w: WorkItem) { Task { await run { try await store.deleteWork(bot.id, w.id) } } }

    private func fold(_ title: String, open: Binding<Bool>) -> some View {
        Button { Motion.toggle(opening: !open.wrappedValue) { open.wrappedValue.toggle() } } label: {
            HStack(spacing: 5) {
                Text(title)
                Image(systemName: "chevron.right").font(.system(size: 8, weight: .bold)).rotationEffect(.degrees(open.wrappedValue ? 90 : 0)).accessibilityHidden(true)
            }
            .padding(.horizontal, Space.xs)
        }
        .buttonStyle(.acornLink(.acornCallout)).accessibilityValue(open.wrappedValue ? "Open" : "Closed")
    }

    // MARK: Times

    private func timesGroup(_ s: ChiefOfStaff) -> some View {
        SettingsGroup("When it speaks", footer: "Everything else waits for the brief. Two exceptions: something due within 3 hours comes through even when the day\u{2019}s number is used up, and at night only what cannot wait until morning.") {
            SettingsRow(title: "Morning brief") { ClockPicker("Morning brief", time: s.briefAt) { set(ChiefPatch(briefAt: $0)) } }
            RowDivider(inset: 12)
            SettingsRow(title: "Interruptions a day", subtitle: s.budget == 0 ? "Only what is lost within 3 hours" : "At most") {
                PopUpPicker("Interruptions a day", selection: Binding(get: { s.budget }, set: { set(ChiefPatch(budget: $0)) })) {
                    ForEach(0...10, id: \.self) { Text("\($0)").tag($0) }
                }
                .labelsHidden().fixedSize()
            }
            RowDivider(inset: 12)
            SettingsRow(title: "Quiet hours") {
                HStack(spacing: 6) {
                    ClockPicker("Quiet from", time: s.quietFrom) { set(ChiefPatch(quietFrom: $0)) }
                    Text("to").font(.acornCallout).foregroundStyle(AcornColor.inkSecondary).fixedSize()
                    ClockPicker("Quiet until", time: s.quietTo) { set(ChiefPatch(quietTo: $0)) }
                }
            }
        }
    }

    // MARK: What it told

    private func toldGroup(_ told: [Told]) -> some View {
        let shown = showsTold ? told : Array(told.prefix(3))
        return VStack(alignment: .leading, spacing: 10) {
            SettingsGroup("What it told you", footer: "Your answer teaches it what deserves an interruption.") {
                ForEach(Array(shown.enumerated()), id: \.element.id) { i, t in
                    if i > 0 { RowDivider(inset: 12) }
                    VStack(alignment: .leading, spacing: 4) {
                        HStack(alignment: .firstTextBaseline) {
                            Text(t.title).font(.acornBody).foregroundStyle(AcornColor.ink)
                            Spacer(minLength: 8)
                            Text(t.at.shortRelative).font(.acornCaption).foregroundStyle(AcornColor.inkTertiary)
                        }
                        Text(line(t)).font(.acornCaption).foregroundStyle(AcornColor.inkSecondary).fixedSize(horizontal: false, vertical: true)
                        ToldFeedbackRow(botId: bot.id, toldId: t.id, chosen: t.feedback)
                    }
                    .padding(12)
                }
            }
            if told.count > 3 { fold(showsTold ? "Show Less" : "Show All \(told.count)", open: $showsTold) }
        }
    }

    private func line(_ t: Told) -> String {
        switch t.state {
        case .sent: t.whyNow.isEmpty ? "Told at once" : "Told at once: \(t.whyNow)"
        case .held: "Waits for the brief: \(t.reason ?? "it is not urgent.")"
        case .brief: "In the brief: \(t.reason ?? "it was not urgent.")"
        }
    }

    // MARK: Lessons

    private func lessonsGroup(_ lessons: [ChiefLesson]) -> some View {
        SettingsGroup("What it learned from you", footer: "Only you teach it: with the buttons under a message, or in the chat (\u{201C}always tell me at once when the school writes\u{201D}).") {
            if lessons.isEmpty {
                Text("Nothing yet.").font(.acornCallout).foregroundStyle(AcornColor.inkSecondary).padding(12)
            }
            ForEach(Array(lessons.enumerated()), id: \.element.id) { i, l in
                if i > 0 { RowDivider(inset: 12) }
                SettingsRow(title: l.title, subtitle: l.text) {
                    Button { Task { await run { try await store.deleteLesson(bot.id, l.id) } } } label: { Image(systemName: "xmark") }
                        .buttonStyle(.acornIcon(size: 26)).accessibilityLabel("Forget this: \(l.text)").help("Forget this")
                }
            }
        }
    }
}

/// A time of day that the server keeps as "07:00".
private struct ClockPicker: View {
    var title: String
    var time: String
    var set: (String) -> Void
    /// What the user picks now; it goes to the server when they stop.
    @State private var picked: Date?

    init(_ title: String, time: String, set: @escaping (String) -> Void) {
        self.title = title
        self.time = time
        self.set = set
    }

    private var stored: Date {
        let c = ChiefOfStaff.clock(time)
        return Calendar.current.date(bySettingHour: c.hour, minute: c.minute, second: 0, of: Date()) ?? Date()
    }

    var body: some View {
        DatePicker(title, selection: Binding(get: { picked ?? stored }, set: { picked = $0 }), displayedComponents: .hourAndMinute)
            .labelsHidden().fixedSize()
            .task(id: picked) {
                guard let picked, (try? await Task.sleep(for: .seconds(0.8))) != nil else { return }
                let c = Calendar.current.dateComponents([.hour, .minute], from: picked)
                let text = ChiefOfStaff.clock(hour: c.hour ?? 0, minute: c.minute ?? 0)
                if text != time { set(text) }
            }
            .onChange(of: time) { picked = nil }
    }
}

/// One piece of open work: tick it off, or open it.
struct WorkRow: View {
    var work: WorkItem
    var onDone: () -> Void
    var onEdit: (() -> Void)?
    var onDrop: (() -> Void)?
    var onDelete: (() -> Void)?

    private var isOpen: Bool { work.state == .open }

    var body: some View {
        HStack(alignment: .top, spacing: 10) {
            Button(action: onDone) {
                Image(systemName: isOpen ? "circle" : work.state == .done ? "checkmark.circle.fill" : "minus.circle.fill")
                    .font(.system(size: 17)).foregroundStyle(isOpen ? AcornColor.inkTertiary : AcornColor.moss)
                    .frame(width: textScaled(24), height: textScaled(24)).contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            .accessibilityLabel(isOpen ? "Mark as done: \(work.what)" : "Open again: \(work.what)")
            .help(isOpen ? "Mark as done" : "Open again")
            VStack(alignment: .leading, spacing: 2) {
                Text(work.what).font(.acornBody).foregroundStyle(isOpen ? AcornColor.ink : AcornColor.inkSecondary).fixedSize(horizontal: false, vertical: true)
                let detail = isOpen ? work.detail() : work.closed ?? ""
                if !detail.isEmpty {
                    Text(work.isLate() ? "Late · \(detail)" : detail).font(.acornCaption).foregroundStyle(work.isLate() ? AcornColor.rust : AcornColor.inkSecondary)
                        .fixedSize(horizontal: false, vertical: true)
                }
            }
            .frame(maxWidth: .infinity, alignment: .leading)
            .contentShape(Rectangle())
            .modifier(RowVeil(inset: -5, isActive: onEdit != nil))
            .onTapGesture { onEdit?() }
            .accessibilityElement(children: .combine)
            .accessibilityAddTraits(onEdit == nil ? [] : .isButton)
            if onDelete != nil {
                Menu {
                    if let onEdit { Button("Edit…", systemImage: "pencil", action: onEdit) }
                    if let onDrop { Button("No Longer Needed", systemImage: "minus.circle", action: onDrop) }
                    Divider()
                    if let onDelete { Button("Delete", systemImage: "trash", role: .destructive, action: onDelete) }
                } label: { Image(systemName: "ellipsis") }
                    .menuStyle(.button).buttonStyle(.acornIcon(size: 26)).menuIndicator(.hidden).fixedSize()
                    .accessibilityLabel("More for \(work.what)")
            }
        }
        .padding(.horizontal, 12).padding(.vertical, 9)
    }
}

/// New work, or the one that is edited.
struct WorkDraft: Identifiable, Equatable {
    var id: String?
    var what = "", who = "", note = ""
    var owner = OpenWorkOwner.user
    var hasDue = false, hasTime = false
    var due = Date()

    init() {
        due = Calendar.current.date(bySettingHour: 17, minute: 0, second: 0, of: Date().addingTimeInterval(86_400)) ?? Date()
    }

    init(_ w: WorkItem) {
        self.init()
        id = w.id
        what = w.what
        who = w.who ?? ""
        note = w.note ?? ""
        owner = w.owner
        if let d = w.due { due = d; hasDue = true; hasTime = !w.dayOnly }
    }

    var input: WorkInput {
        WorkInput(what: what.trimmingCharacters(in: .whitespacesAndNewlines), who: who.trimmingCharacters(in: .whitespacesAndNewlines), owner: owner,
                  note: note.trimmingCharacters(in: .whitespacesAndNewlines), due: WorkInput.due(hasDue ? due : nil, dayOnly: !hasTime))
    }
}

struct WorkSheet: View {
    var botId: String
    @State var draft: WorkDraft
    @Environment(AcornStore.self) private var store
    @Environment(\.dismiss) private var dismiss
    @State private var error: AcornError?
    @State private var saving = false

    var body: some View {
        SheetScaffold(draft.id == nil ? "Add Open Work" : "Open Work", size: CGSize(width: 520, height: 520),
                      confirm: SheetConfirm("Save", disabled: saving || draft.input.what?.isEmpty != false, action: save)) {
            Form {
                FormTextArea("What has to be done", text: $draft.what, lines: 1...4)
                TextField("With whom", text: $draft.who, prompt: Text("Anna Berg"))
                PopUpPicker("Who has to do it", selection: $draft.owner) {
                    Text("Me").tag(OpenWorkOwner.user)
                    Text("The other person").tag(OpenWorkOwner.other)
                    Text("The bot").tag(OpenWorkOwner.bot)
                }
                Section {
                    Toggle("Due", isOn: $draft.hasDue.animation(Motion.quick))
                    if draft.hasDue {
                        Toggle("At a time", isOn: $draft.hasTime.animation(Motion.quick))
                        DatePicker("When", selection: $draft.due, displayedComponents: draft.hasTime ? [.date, .hourAndMinute] : [.date])
                    }
                }
                FormTextArea("Note", text: $draft.note, lines: 1...4)
                if let error { ErrorMessageView(error) }
            }
            .formStyle(.grouped)
        }
    }

    private func save() {
        saving = true
        Task {
            do {
                try await store.saveWork(botId, id: draft.id, draft.input)
                Haptics.success()
                dismiss()
            } catch { self.error = AcornError.from(error) }
            saving = false
        }
    }
}

/// Under an interruption: three answers that teach the bot.
struct ToldFeedbackRow: View {
    var botId: String
    var toldId: String
    /// nil: read it from the store.
    var chosen: ToldFeedback?
    @Environment(AcornStore.self) private var store
    /// What the user has just tapped, until the server has answered.
    @State private var tapped: ToldFeedback??

    private static let answers: [(ToldFeedback, String)] = [(.notUseful, "Not useful"), (.sooner, "Sooner"), (.always, "Always tell me this")]

    private var current: ToldFeedback? {
        if let tapped { return tapped }
        return store.chiefs[botId]?.told.first { $0.id == toldId }?.feedback ?? chosen
    }

    var body: some View {
        FlowLayout(spacing: 8) {
            ForEach(Self.answers, id: \.0) { kind, title in
                let on = current == kind
                Button { choose(on ? nil : kind) } label: { Chip(title, icon: on ? "checkmark" : nil, isOn: on).contentShape(Rectangle().inset(by: -8)) }
                    .buttonStyle(.plain)
                    .accessibilityAddTraits(on ? .isSelected : [])
                    .accessibilityHint("Teaches the bot when to interrupt you")
            }
        }
        .animation(Motion.quick, value: current)
        .padding(.top, 2)
    }

    private func choose(_ kind: ToldFeedback?) {
        tapped = .some(kind)
        Haptics.success()
        Task {
            do {
                try await store.toldFeedback(botId, toldId, kind)
                if store.chiefs[botId] != nil { tapped = nil }
            } catch {
                tapped = nil
                store.report(error)
            }
        }
    }
}

/// The open work of a bot in its details: the next five, and the way to all.
struct InspectorWork: View {
    var bot: Bot
    @Environment(AcornStore.self) private var store

    var body: some View {
        let open = store.chiefs[bot.id]?.work.open ?? []
        VStack(alignment: .leading, spacing: 8) {
            if open.isEmpty { Text("Nothing is open.").font(.acornCallout).foregroundStyle(AcornColor.inkTertiary) }
            ForEach(open.prefix(5)) { w in
                WorkRow(work: w, onDone: { done(w) }).padding(.horizontal, -12).padding(.vertical, -5)
            }
            if open.count > 5 { Text("\(open.count - 5) more").font(.acornCaption).foregroundStyle(AcornColor.inkTertiary) }
        }
        .animation(Motion.standard, value: open.map(\.id))
    }

    private func done(_ w: WorkItem) {
        Task { do { try await store.saveWork(bot.id, id: w.id, WorkInput(state: .done)) } catch { store.report(error) } }
    }
}
