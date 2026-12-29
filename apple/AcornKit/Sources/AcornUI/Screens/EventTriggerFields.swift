import SwiftUI

struct EventDraft: Hashable {
    struct Filter: Identifiable, Hashable {
        var id = UUID()
        var field: String
        var op: EventFilterOp
        var text: String

        init(field: String, op: EventFilterOp, text: String) {
            self.field = field
            self.op = op
            self.text = text
        }

        init(_ f: EventFilter) { self.init(field: f.field, op: f.op, text: f.values.map(Self.written).joined(separator: ", ")) }

        static func written(_ value: String) -> String {
            guard value.contains(",") || value.hasPrefix("\"") || value != value.trimmed else { return value }
            return "\"" + value.replacingOccurrences(of: "\"", with: "\"\"") + "\""
        }

        var values: [String] {
            var values: [String] = [], rest = text[...]
            while !rest.isEmpty {
                let next: String
                if let quoted = Self.quoted(&rest) { next = quoted } else {
                    let end = rest.firstIndex(of: ",") ?? rest.endIndex
                    next = String(rest[..<end]).trimmed
                    rest = rest[end...].dropFirst()
                }
                if !next.isEmpty { values.append(next) }
            }
            return values
        }

        private static func quoted(_ rest: inout Substring) -> String? {
            var i = rest.drop(while: \.isWhitespace)
            guard i.popFirst() == "\"" else { return nil }
            var value = ""
            while let c = i.popFirst() {
                if c != "\"" { value.append(c); continue }
                if i.first == "\"" { value.append("\""); i.removeFirst(); continue }
                i = i.drop(while: \.isWhitespace)
                guard i.isEmpty || i.popFirst() == "," else { return nil }
                rest = i
                return value
            }
            return nil
        }
    }

    var source: String
    var accountId = ""
    var events: Set<String> = []
    var filters: [Filter] = []
    var folder = ""
    var leadMinutes = 15

    init(_ app: EventApp) {
        source = app.rawValue
        switch app {
        case .email: events = ["message.received"]
        case .calendar: events = ["event.starts_soon"]
        }
    }

    init(_ c: EventConfig) {
        source = c.source
        accountId = c.accountId ?? ""
        events = Set(c.events)
        filters = (c.filters ?? []).map(Filter.init)
        folder = c.folder ?? ""
        leadMinutes = c.leadMinutes ?? 15
    }

    var app: EventApp? { EventApp(rawValue: source) }

    var config: EventConfig {
        var c = EventConfig(source: source, accountId: accountId.isEmpty ? nil : accountId, events: events.sorted())
        let list = filters.map { EventFilter(field: $0.field, op: $0.op, values: $0.values) }.filter { !$0.values.isEmpty }
        c.filters = list.isEmpty ? nil : list
        if app == .email, !folder.isEmpty { c.folder = folder }
        if app == .calendar, events.contains("event.starts_soon") { c.leadMinutes = leadMinutes }
        return c
    }

    func missing(_ label: String) -> String? {
        if events.isEmpty { return String(localized: "Pick at least one \(label) event.") }
        if app == .email, accountId.isEmpty { return String(localized: "Connect a mailbox for the “New mail” trigger first.") }
        return nil
    }
}

struct EventTriggerFields: View {
    @Binding var draft: EventDraft
    var botId: String
    @Environment(AcornStore.self) private var store
    @State private var connecting = false
    @State private var options: EventOptions?
    @State private var optionsError: AcornError?
    @State private var sample: EventSample?
    @State private var sampled: EventConfig?
    @State private var sampling = false
    @State private var sampleError: AcornError?

    var body: some View {
        let def = store.eventCatalog?.source(draft.source)
        Group {
            if let def {
                account(def)
                if draft.app == .email { folder }
                if def.events.count > 1 { eventToggles(def) }
                if draft.app == .calendar { calendar }
                filters(def)
                preview
                Text(timing).font(.acornCaption).foregroundStyle(AcornColor.inkTertiary)
            } else if store.eventCatalog != nil {
                Text("Acorn cannot watch this app. Remove this trigger, and use a schedule or a webhook in its place.").font(.acornCaption).foregroundStyle(AcornColor.inkSecondary)
            } else {
                HStack { Spacer(); ProgressView().controlSize(.small); Spacer() }
            }
        }
        .loads {
            await store.refreshEventCatalog()
            if draft.accountId.isEmpty, let c = store.eventCatalog, let only = c.accounts(of: draft.source).first,
               c.accounts(of: draft.source).count == 1 { draft.accountId = only.id }
        }
        .loads(id: draft.accountId) { await loadOptions() }
        .sheet(isPresented: $connecting) {
            AddMailAccountSheet { draft.accountId = $0.id }
        }
    }

    @ViewBuilder private func account(_ def: EventSourceDef) -> some View {
        let accounts = store.eventCatalog?.accounts(of: def.id) ?? []
        if def.account != "none" {
            if !accounts.isEmpty {
                PopUpPicker(String(localized: "Mailbox"), selection: $draft.accountId) {
                    if draft.accountId.isEmpty { Text("Choose…").tag("") }
                    ForEach(accounts) { Text($0.name).tag($0.id) }
                    if !draft.accountId.isEmpty, !accounts.contains(where: { $0.id == draft.accountId }) { Text("Disconnected account").tag(draft.accountId) }
                }
            }
            Button { connecting = true } label: {
                Label(accounts.isEmpty ? String(localized: "Connect a Mailbox") : String(localized: "Connect another account"), systemImage: "person.badge.plus")
            }
            .buttonStyle(.borderless)
            if let optionsError {
                Text(optionsError.message).font(.acornCaption).foregroundStyle(AcornColor.rust).fixedSize(horizontal: false, vertical: true)
            }
        }
    }

    private func loadOptions() async {
        options = nil
        optionsError = nil
        guard !draft.accountId.isEmpty else { return }
        let id = draft.accountId
        do {
            let o = try await store.api.eventOptions(account: id)
            if id == draft.accountId { withAnimation(Motion.quick) { options = o } }
        } catch {
            if id == draft.accountId, !Task.isCancelled { optionsError = AcornError.from(error) }
        }
    }

    @ViewBuilder private var folder: some View {
        let folders = options?.folders ?? []
        if !folders.isEmpty {
            PopUpPicker(String(localized: "Folder"), selection: $draft.folder) {
                Text("Inbox").tag("")
                ForEach(folders.filter { $0.uppercased() != "INBOX" }, id: \.self) { Text($0).tag($0) }
                if draft.folder.uppercased() == "INBOX" { Text("Inbox").tag(draft.folder) }
                else if !draft.folder.isEmpty, !folders.contains(draft.folder) { Text(draft.folder).tag(draft.folder) }
            }
        }
    }

    private func eventToggles(_ def: EventSourceDef) -> some View {
        ForEach(def.events, id: \.name) { e in
            Toggle(e.label, isOn: Binding(get: { draft.events.contains(e.name) }, set: { on in
                withAnimation(Motion.standard) { if on { draft.events.insert(e.name) } else { draft.events.remove(e.name) } }
            }))
            .tint(AcornColor.moss)
        }
    }

    @ViewBuilder private var calendar: some View {
        if draft.events.contains("event.starts_soon") {
            PopUpPicker(String(localized: "Start"), selection: $draft.leadMinutes) {
                ForEach(Array(Set([5, 10, 15, 30, 60, 120, 1440, draft.leadMinutes])).sorted(), id: \.self) { m in
                    Text(Self.lead(m)).tag(m)
                }
            }
        }
        Text("Uses the calendar of your devices. The bot needs the calendar under Access in its settings.")
            .font(.acornCaption).foregroundStyle(AcornColor.inkTertiary)
    }

    static func lead(_ m: Int) -> String {
        if m == 1440 { return String(localized: "1 day before") }
        if m % 60 == 0 { return m == 60 ? String(localized: "1 hour before") : String(localized: "\(m / 60) hours before") }
        return String(localized: "\(m) minutes before")
    }

    @ViewBuilder private func filters(_ def: EventSourceDef) -> some View {
        ForEach($draft.filters) { $f in
            let field = def.fields.first { $0.name == f.field }
            VStack(alignment: .leading, spacing: 6) {
                HStack(spacing: 6) {
                    PopUpPicker(String(localized: "Field"), selection: $f.field) {
                        ForEach(def.fields, id: \.name) { Text($0.label).tag($0.name) }
                    }
                    .labelsHidden().fixedSize()
                    PopUpPicker(String(localized: "Rule"), selection: $f.op) {
                        ForEach(EventFilterOp.allCases.filter { $0 != .contains || field?.text == true || f.op == .contains }, id: \.self) { Text($0.label).tag($0) }
                    }
                    .labelsHidden().fixedSize()
                    Spacer(minLength: 0)
                    removeButton(String(localized: "Remove Filter")) { draft.filters.removeAll { $0.id == f.id } }
                }
                TextField("Value", text: $f.text, prompt: Text(field?.example ?? String(localized: "Value")))
                    .labelsHidden()
                    .autocorrectionDisabled()
                    #if os(iOS)
                    .textInputAutocapitalization(.never)
                    #endif
            }
            .onChange(of: f.field) { _, now in
                if f.op == .contains, def.fields.first(where: { $0.name == now })?.text != true { f.op = .is }
            }
        }
        Menu {
            ForEach(def.fields, id: \.name) { d in
                Button(d.label) {
                    withAnimation(Motion.standard) {
                        draft.filters.append(.init(field: d.name, op: d.text ? .contains : .is, text: ""))
                    }
                }
            }
        } label: {
            Label(draft.filters.isEmpty ? "Only Some of Them…" : "Add Filter", systemImage: "line.3.horizontal.decrease")
        }
        .menuStyle(.button).buttonStyle(.borderless)
        #if os(macOS)
        .fixedSize()
        #endif
        if !draft.filters.isEmpty {
            Text("All filters must fit. In one filter, separate several values with commas; one of them is enough. Put a value that has a comma in quotes.")
                .font(.acornCaption).foregroundStyle(AcornColor.inkTertiary)
        }
    }

    @ViewBuilder private var preview: some View {
        let current = draft.config
        let def = store.eventCatalog?.source(draft.source)
        let label = def?.label ?? ""
        HStack(spacing: 8) {
            Button { look(current) } label: { Label("Show Recent Matches", systemImage: "sparkle.magnifyingglass") }
                .buttonStyle(.borderless)
                .disabled(sampling || draft.missing(label) != nil)
            if sampling { ProgressView().controlSize(.small).transition(.opacity) }
        }
        if let sampleError, sampled == current {
            Text(sampleError.message).font(.acornCaption).foregroundStyle(AcornColor.rust).fixedSize(horizontal: false, vertical: true)
        } else if let sample, sampled == current {
            if sample.events.isEmpty {
                Text("Nothing in \(sample.span) matches. New events still start the routine.").font(.acornCaption).foregroundStyle(AcornColor.inkSecondary)
            } else {
                VStack(alignment: .leading, spacing: 8) {
                    Text("\(sample.events.count) in \(sample.span) would have started it:").font(.acornCaption).foregroundStyle(AcornColor.inkSecondary)
                    ForEach(Array(sample.events.prefix(5).enumerated()), id: \.offset) { _, e in EventRow(event: e, label: def?.events.first { $0.name == e.name }?.label) }
                    if sample.events.count > 5 { Text("and \(sample.events.count - 5) more").font(.acornCaption).foregroundStyle(AcornColor.inkTertiary) }
                }
                .padding(.vertical, 2)
            }
        }
    }

    private func look(_ config: EventConfig) {
        withAnimation(Motion.quick) { sampling = true }
        Task {
            do {
                let s = try await store.api.eventSample(botId: botId, event: config)
                withAnimation(Motion.standard) { sample = s; sampleError = nil; sampled = config }
            } catch {
                withAnimation(Motion.standard) { sample = nil; sampleError = AcornError.from(error); sampled = config }
            }
            withAnimation(Motion.quick) { sampling = false }
        }
    }

    private var timing: String {
        let often = draft.app == .calendar ? String(localized: "Looks every 5 minutes and starts with events from now on.")
            : String(localized: "Looks every 2 minutes and starts with events from now on.")
        return often + " " + String(localized: "Several events at once make one run.")
    }

    private func removeButton(_ label: String, action: @escaping () -> Void) -> some View {
        Button { withAnimation(Motion.standard, action) } label: { Image(systemName: "minus.circle") }
            .buttonStyle(.borderless)
            .help(label)
            .accessibilityLabel(label)
    }
}

struct EventRow: View {
    var event: AppEvent
    var label: String?

    var body: some View {
        VStack(alignment: .leading, spacing: 1) {
            Text(event.title).font(.acornCallout).foregroundStyle(AcornColor.ink).lineLimit(1)
            Text(detail).font(.acornCaption).foregroundStyle(AcornColor.inkTertiary).lineLimit(1)
        }
        .accessibilityElement(children: .combine)
    }

    private var detail: String {
        [event.source == "email" ? nil : label, event.actor?.nonEmpty, event.at.map { $0.formatted(.relative(presentation: .named)) }].compactMap { $0 }.joined(separator: " · ")
    }
}

struct EventStatus: View {
    var routine: Routine
    var trigger: RoutineTrigger
    var event: EventConfig
    @Environment(AcornStore.self) private var store
    @State private var connecting = false

    var body: some View {
        VStack(alignment: .leading, spacing: 6) {
            TriggerStatus(routine: routine, trigger: trigger, facts: facts, canCheck: !trigger.paused) {
                if let n = trigger.state?.waiting, n > 0 {
                    Label(n == 1 ? "1 event waits for its run" : "\(n) events wait for one run", systemImage: "tray.and.arrow.down")
                        .font(.acornCaption).foregroundStyle(AcornColor.inkSecondary)
                }
            } actions: { run in
                if trigger.paused, trigger.state?.pausedReason != nil, event.app == .email {
                    Button { connecting = true } label: { Label("Sign In Again…", systemImage: "person.badge.key") }
                        .buttonStyle(.acornSecondary(small: true))
                        .sheet(isPresented: $connecting) {
                            AddMailAccountSheet { account in run { try await reconnected(account.id) } }
                        }
                }
            }
        }
    }

    private var facts: [String] {
        let state = trigger.state
        var parts: [String] = []
        if let at = state?.lastCheckAt { parts.append(String(localized: "checked \(at.formatted(.relative(presentation: .named)))")) }
        else { parts.append(String(localized: "not checked yet")) }
        if let at = state?.lastChangeAt { parts.append(String(localized: "last event \(at.formatted(.relative(presentation: .named)))")) }
        return parts
    }

    private func reconnected(_ id: String) async throws {
        if id != event.accountId {
            var input = routine.input
            input.triggers = routine.triggers.map { t in
                guard t.id == trigger.id else { return t }
                var n = t
                n.event?.accountId = id
                return n
            }
            try await store.saveRoutine(id: routine.id, input)
        }
        try await store.resume(routine, trigger: trigger.id)
    }
}
