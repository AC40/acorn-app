import SwiftUI

/// An event trigger while the routine editor is open.
struct EventDraft: Hashable {
    struct Filter: Identifiable, Hashable {
        var id = UUID()
        var field: String
        var op: EventFilterOp
        /// Several values with commas between them. A value that has a comma
        /// itself stands in quotes.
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

        /// Takes a value in quotes with its comma from the start of `rest`.
        /// Nil, and nothing taken, when it is not one from end to end.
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
    var repos: [String] = []
    /// The repository in the text field, not added yet.
    var repo = ""
    var folder = ""
    var leadMinutes = 15

    init(_ app: EventApp) {
        source = app.rawValue
        switch app {
        case .email: events = ["message.received"]
        case .github: events = ["issue.opened", "pull_request.opened"]
        case .linear: events = ["issue.created"]
        case .calendar: events = ["event.starts_soon"]
        }
    }

    init(_ c: EventConfig) {
        source = c.source
        accountId = c.accountId ?? ""
        events = Set(c.events)
        filters = (c.filters ?? []).map(Filter.init)
        repos = c.repos ?? []
        folder = c.folder ?? ""
        leadMinutes = c.leadMinutes ?? 15
    }

    var app: EventApp? { EventApp(rawValue: source) }

    /// The selection to send. An empty filter row counts as none.
    var config: EventConfig {
        var c = EventConfig(source: source, accountId: accountId.isEmpty ? nil : accountId, events: events.sorted())
        let list = filters.map { EventFilter(field: $0.field, op: $0.op, values: $0.values) }.filter { !$0.values.isEmpty }
        c.filters = list.isEmpty ? nil : list
        if app == .github { c.repos = repos + (Self.repoName(repo).map { repos.contains($0) ? [] : [$0] } ?? []) }
        if app == .email, !folder.isEmpty { c.folder = folder }
        if app == .calendar, events.contains("event.starts_soon") { c.leadMinutes = leadMinutes }
        return c
    }

    /// What is missing, in words; nil when it can be saved.
    func missing(_ label: String) -> String? {
        if events.isEmpty { return String(localized: "Pick at least one \(label) event.") }
        if app == .github, config.repos?.isEmpty != false { return String(localized: "Pick a repository, written as owner/name.") }
        if app == .email, accountId.isEmpty { return String(localized: "Connect a mailbox for the “New mail” trigger first.") }
        if app == .linear, accountId.isEmpty { return String(localized: "Connect Linear for its trigger first.") }
        return nil
    }

    /// "https://github.com/acme/site/issues" → "acme/site"; nil when it is no repository.
    static func repoName(_ s: String) -> String? {
        var t = s.trimmingCharacters(in: .whitespacesAndNewlines)
        for p in ["https://", "http://", "www.", "github.com/", "git@github.com:"] where t.hasPrefix(p) { t.removeFirst(p.count) }
        let parts = t.split(separator: "/").prefix(2).map(String.init)
        guard parts.count == 2 else { return nil }
        let name = parts[1].hasSuffix(".git") ? String(parts[1].dropLast(4)) : parts[1]
        return name.isEmpty ? nil : parts[0] + "/" + name
    }
}

/// The fields of an event trigger: account, place, events, filters, and what
/// it would have found lately.
struct EventTriggerFields: View {
    @Binding var draft: EventDraft
    var botId: String
    @Environment(AcornStore.self) private var store
    @State private var connecting = false
    @State private var options: EventOptions?
    @State private var optionsError: AcornError?
    @State private var showsEvents = false
    @State private var sample: EventSample?
    @State private var sampled: EventConfig?
    @State private var sampling = false
    @State private var sampleError: AcornError?

    var body: some View {
        let def = store.eventCatalog?.source(draft.source)
        Group {
            if let def {
                account(def)
                switch draft.app {
                case .github: repositories
                case .email: folder
                default: EmptyView()
                }
                events(def)
                if draft.app == .calendar { calendar }
                filters(def)
                preview
                Text(timing(def)).font(.acornCaption).foregroundStyle(AcornColor.inkTertiary)
            } else if store.eventCatalog != nil {
                Text("This app is not known here. Update Acorn to change this trigger.").font(.acornCaption).foregroundStyle(AcornColor.inkSecondary)
            } else {
                HStack { Spacer(); ProgressView().controlSize(.small); Spacer() }
            }
        }
        .task {
            await store.refreshEventCatalog()
            // One account needs no choice.
            if draft.accountId.isEmpty, let c = store.eventCatalog, let only = c.accounts(of: draft.source).first,
               c.accounts(of: draft.source).count == 1 { draft.accountId = only.id }
        }
        .task(id: draft.accountId) { await loadOptions() }
        .sheet(isPresented: $connecting) {
            if let account = draft.app?.account { EventAccountSheet(account) { draft.accountId = $0 } }
        }
    }

    // MARK: Account

    @ViewBuilder private func account(_ def: EventSourceDef) -> some View {
        let accounts = store.eventCatalog?.accounts(of: def.id) ?? []
        if def.account != "none" {
            if !accounts.isEmpty {
                PopUpPicker(def.id == "email" ? String(localized: "Mailbox") : String(localized: "Account"), selection: $draft.accountId) {
                    if def.account == "optional" { Text("None, public repositories only").tag("") } else if draft.accountId.isEmpty { Text("Choose…").tag("") }
                    ForEach(accounts) { Text($0.name).tag($0.id) }
                    if !draft.accountId.isEmpty, !accounts.contains(where: { $0.id == draft.accountId }) { Text("Disconnected account").tag(draft.accountId) }
                }
            } else if def.account == "optional" {
                Text("Public repositories work without an account. Connect one for private repositories and faster checks.")
                    .font(.acornCaption).foregroundStyle(AcornColor.inkSecondary)
            }
            Button { connecting = true } label: {
                Label(accounts.isEmpty ? (draft.app?.account?.connectTitle ?? String(localized: "Connect")) : String(localized: "Connect another account"), systemImage: "person.badge.plus")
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

    // MARK: Place

    @ViewBuilder private var repositories: some View {
        ForEach(draft.repos, id: \.self) { repo in
            HStack {
                Image(systemName: "folder").foregroundStyle(AcornColor.inkTertiary)
                Text(repo).font(.acornMono)
                Spacer()
                removeButton(String(localized: "Remove \(repo)")) { draft.repos.removeAll { $0 == repo } }
            }
        }
        let choices = (options?.repos ?? []).filter { !draft.repos.contains($0) }
        HStack(spacing: 8) {
            TextField("Repository", text: $draft.repo, prompt: Text("owner/name, or a GitHub link"))
                .labelsHidden()
                .font(.acornMono)
                .autocorrectionDisabled()
                #if os(iOS)
                .textInputAutocapitalization(.never)
                .keyboardType(.URL)
                #endif
                .onSubmit(addRepo)
            if EventDraft.repoName(draft.repo) != nil {
                Button("Add", action: addRepo).buttonStyle(.borderless)
            } else if !choices.isEmpty {
                Menu("Choose") {
                    ForEach(choices.prefix(100), id: \.self) { r in Button(r) { withAnimation(Motion.standard) { draft.repos.append(r) } } }
                }
                .menuStyle(.button).buttonStyle(.borderless).fixedSize()
            }
        }
    }

    private func addRepo() {
        guard let name = EventDraft.repoName(draft.repo) else { return }
        withAnimation(Motion.standard) {
            if !draft.repos.contains(where: { $0.lowercased() == name.lowercased() }) { draft.repos.append(name) }
            draft.repo = ""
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

    // MARK: Events

    @ViewBuilder private func events(_ def: EventSourceDef) -> some View {
        if def.events.count > 6 {
            DisclosureGroup(isExpanded: $showsEvents) { eventToggles(def) } label: {
                VStack(alignment: .leading, spacing: 2) {
                    Text("Events")
                    Text(def.events.filter { draft.events.contains($0.name) }.map(\.label).joined(separator: ", ").nonEmpty ?? String(localized: "None picked"))
                        .font(.acornCaption).foregroundStyle(AcornColor.inkSecondary).lineLimit(2)
                }
                .togglesDisclosure($showsEvents)
            }
        } else if def.events.count > 1 {
            eventToggles(def)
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

    // MARK: Filters

    @ViewBuilder private func filters(_ def: EventSourceDef) -> some View {
        ForEach($draft.filters) { $f in
            let field = def.fields.first { $0.name == f.field }
            let ready = options?.values(for: f.field) ?? []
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
                HStack(spacing: 8) {
                    TextField("Value", text: $f.text, prompt: Text(field?.example ?? String(localized: "Value")))
                        .labelsHidden()
                        .autocorrectionDisabled()
                        #if os(iOS)
                        .textInputAutocapitalization(.never)
                        #endif
                    if !ready.isEmpty {
                        Menu("Choose") {
                            ForEach(ready, id: \.self) { v in
                                Button(v) { f.text = (f.text.trimmed.isEmpty ? "" : f.text + ", ") + EventDraft.Filter.written(v) }
                            }
                        }
                        .menuStyle(.button).buttonStyle(.borderless).fixedSize()
                    }
                }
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

    // MARK: Sample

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

    private func timing(_ def: EventSourceDef) -> String {
        let often: String
        switch draft.app {
        case .calendar: often = String(localized: "Looks every 5 minutes and starts with events from now on.")
        case .github where draft.accountId.isEmpty: often = String(localized: "Looks every 10 minutes for each repository and starts with events from now on.")
        default: often = String(localized: "Looks every 2 minutes and starts with events from now on.")
        }
        return often + " " + String(localized: "Several events at once make one run.")
            + (def.instant ? " " + String(localized: "For events within seconds, open the routine after you save it.") : "")
    }

    private func removeButton(_ label: String, action: @escaping () -> Void) -> some View {
        Button { withAnimation(Motion.standard, action) } label: { Image(systemName: "minus.circle") }
            .buttonStyle(.borderless)
            .help(label)
            .accessibilityLabel(label)
    }
}

/// One event of an app: what, who and when.
struct EventRow: View {
    var event: AppEvent
    /// "Issue opened"; left out for mail, where every event is the same.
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

// MARK: - Status

/// The state of an event trigger in the routine's page: account, last look,
/// waiting events, errors, and delivery at once.
struct EventStatus: View {
    var routine: Routine
    var trigger: RoutineTrigger
    var event: EventConfig
    @Environment(AcornStore.self) private var store
    @State private var connecting = false

    var body: some View {
        VStack(alignment: .leading, spacing: 6) {
            TriggerStatus(routine: routine, trigger: trigger, facts: facts, canCheck: !trigger.paused && !(event.signed == true && event.accountId == nil)) {
                if let n = trigger.state?.waiting, n > 0 {
                    Label(n == 1 ? "1 event waits for its run" : "\(n) events wait for one run", systemImage: "tray.and.arrow.down")
                        .font(.acornCaption).foregroundStyle(AcornColor.inkSecondary)
                }
            } actions: { run in
                if trigger.paused, trigger.state?.pausedReason != nil, event.accountId != nil, let account = event.app?.account {
                    Button { connecting = true } label: { Label("Sign In Again…", systemImage: "person.badge.key") }
                        .buttonStyle(.acornSecondary(small: true))
                        .sheet(isPresented: $connecting) {
                            EventAccountSheet(account) { id in run { try await reconnected(id) } }
                        }
                }
            }
            if store.eventCatalog?.source(event.source)?.instant == true, let url = event.url, let app = event.app {
                InstantDelivery(routine: routine, triggerId: trigger.id, app: app, url: store.fullURL(url), repos: event.repos ?? [], signed: event.signed == true)
            }
        }
        .task { if store.eventCatalog == nil { await store.refreshEventCatalog() } }
    }

    private var facts: [String] {
        let state = trigger.state
        var parts: [String] = []
        // The words of a mail trigger name the mailbox already.
        if event.app != .email, let id = event.accountId, let c = store.eventCatalog {
            parts.append(c.accounts.first { $0.id == id }?.name ?? String(localized: "Disconnected account"))
        }
        if event.signed == true { parts.append(String(localized: "events come at once")) }
        if let at = state?.lastCheckAt { parts.append(String(localized: "checked \(at.formatted(.relative(presentation: .named)))")) }
        else if event.signed != true { parts.append(String(localized: "not checked yet")) }
        if let at = state?.lastChangeAt { parts.append(String(localized: "last event \(at.formatted(.relative(presentation: .named)))")) }
        return parts
    }

    /// The same account keeps its id; another one takes its place in this
    /// trigger. Either way the trigger goes on and catches up.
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

/// Lets GitHub or Linear call Acorn, so that events come within seconds.
struct InstantDelivery: View {
    var routine: Routine
    var triggerId: String
    var app: EventApp
    var url: String
    var repos: [String]
    var signed: Bool
    @Environment(AcornStore.self) private var store
    @State private var open = false
    @State private var secret = ""
    @State private var shown: String?
    @State private var busy = false
    @State private var error: AcornError?

    var body: some View {
        DisclosureGroup(isExpanded: $open) {
            VStack(alignment: .leading, spacing: 10) {
                if ServerAddress.isPrivate(url) {
                    Label("\(name) must reach this address from the internet, but it is private. Without that, Acorn goes on looking every few minutes.", systemImage: "exclamationmark.triangle")
                        .foregroundStyle(AcornColor.inkSecondary)
                }
                if app == .github {
                    Text(repos.count == 1 ? "1. Open the webhook page of the repository." : "1. Open the webhook page of each repository.")
                    ForEach(repos, id: \.self) { r in
                        if let u = URL(string: "https://github.com/\(r)/settings/hooks/new") { Link(r, destination: u).foregroundStyle(AcornColor.accent) }
                    }
                    Text("2. Enter this address, content type application/json, and the secret. Then choose “Send me everything”.")
                } else {
                    Text("1. In Linear, open Settings › API › Webhooks, add a webhook with this address, and pick Issues and Comments.")
                    if let u = URL(string: "https://linear.app/settings/api") { Link("Open Linear's API settings", destination: u).foregroundStyle(AcornColor.accent) }
                }
                copyRow(String(localized: "Address"), url)
                if app == .github {
                    if let shown { copyRow(String(localized: "Secret"), shown) } else {
                        Button(signed ? "Show the Secret" : "Make a Secret") { makeOrShow() }.buttonStyle(.acornSecondary(small: true)).disabled(busy)
                    }
                } else if !signed {
                    Text("2. Paste the signing secret that Linear shows.")
                    HStack {
                        SecureField("Signing secret", text: $secret, prompt: Text("lin_wh_…")).labelsHidden().font(.acornMono)
                        Button("Save") { save(secret.trimmingCharacters(in: .whitespacesAndNewlines)) }
                            .buttonStyle(.acornSecondary(small: true))
                            .disabled(busy || secret.trimmingCharacters(in: .whitespaces).isEmpty)
                    }
                }
                if signed {
                    Button("Turn Off") { off() }.buttonStyle(.borderless).disabled(busy)
                }
                if let error { Text(error.message).foregroundStyle(AcornColor.rust) }
            }
            .font(.acornCaption)
            .foregroundStyle(AcornColor.inkSecondary)
            .padding(.top, 6)
            .frame(maxWidth: .infinity, alignment: .leading)
        } label: {
            Label(signed ? "Events come at once" : "Get events at once", systemImage: signed ? "bolt.fill" : "bolt")
                .font(.acornCaption.weight(.medium))
                .foregroundStyle(signed ? AcornColor.moss : AcornColor.inkSecondary)
                .togglesDisclosure($open)
        }
    }

    private var name: String { app == .github ? "GitHub" : "Linear" }

    private func copyRow(_ label: String, _ value: String) -> some View {
        HStack(spacing: 8) {
            Text(label).font(.acornMicro.weight(.semibold)).foregroundStyle(AcornColor.inkTertiary).frame(width: textScaled(50), alignment: .leading)
            Text(value).font(.acornMono).foregroundStyle(AcornColor.ink).lineLimit(2).truncationMode(.middle).textSelection(.enabled)
            Spacer(minLength: 4)
            CopyButton(text: value)
        }
    }

    private func act(_ work: @escaping () async throws -> Void) {
        busy = true
        Task {
            do { try await work(); error = nil; Haptics.success() } catch { self.error = AcornError.from(error) }
            busy = false
        }
    }

    private func makeOrShow() {
        act {
            let s = signed ? try await store.api.webhookSecrets(routine: routine.id, trigger: triggerId).signingSecret
                : try await store.api.setSigningSecret(routine: routine.id, trigger: triggerId, secret: nil)
            guard let s else { throw AcornError(code: "no_secret", message: String(localized: "The server has no secret for this address."), hint: String(localized: "Turn it off here and make a new one.")) }
            withAnimation(Motion.standard) { shown = s }
            await store.refreshRoutines()
        }
    }

    private func save(_ s: String) {
        act {
            _ = try await store.api.setSigningSecret(routine: routine.id, trigger: triggerId, secret: s)
            secret = ""
            await store.refreshRoutines()
        }
    }

    private func off() {
        act {
            try await store.api.deleteSigningSecret(routine: routine.id, trigger: triggerId)
            shown = nil
            await store.refreshRoutines()
        }
    }
}
