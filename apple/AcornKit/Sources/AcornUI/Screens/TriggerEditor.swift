import SwiftUI

/// One trigger while the routine editor is open. A trigger that exists on
/// the server keeps its id and state (`original`), so saving keeps its
/// webhook key, its watch baseline and its next run.
struct TriggerDraft: Identifiable, Hashable {
    var id = UUID()
    var original: RoutineTrigger?
    var type: TriggerType
    var schedule: ScheduleDraft = .dailyAt(hour: 8, minute: 0)
    var kind: WatchKind = .url
    var url = ""
    var selector = ""
    var contains = ""
    var command = ""
    var path = ""
    var connectionId = ""
    var tool = ""
    var arguments = ""
    var everyMinutes = WatchConfig.defaultSeconds / 60
    var postNoChanges = false
    var event = EventDraft(.email)

    init(event app: EventApp) {
        type = .event
        event = EventDraft(app)
    }

    init(type: TriggerType, kind: WatchKind = .url, schedule: ScheduleDraft? = nil) {
        self.type = type
        self.kind = kind
        if let schedule { self.schedule = schedule }
    }

    init(_ trigger: RoutineTrigger) {
        original = trigger
        type = trigger.type
        if let e = trigger.event { event = EventDraft(e) }
        if let s = trigger.schedule { schedule = ScheduleDraft(s) }
        if let w = trigger.watch {
            kind = w.source.kind
            url = w.source.url ?? ""
            selector = w.source.selector ?? ""
            contains = w.source.contains ?? ""
            command = w.source.command ?? ""
            path = w.source.path ?? ""
            connectionId = w.source.connectionId ?? ""
            tool = w.source.tool ?? ""
            arguments = w.source.arguments.flatMap(Self.text) ?? ""
            everyMinutes = Self.minutes(w)
            postNoChanges = w.postNoChanges
        }
    }

    var title: String {
        switch type {
        case .schedule: return String(localized: "Schedule")
        case .webhook: return String(localized: "Webhook")
        case .event: return event.app?.addTitle ?? String(localized: "App")
        case .watch: return kind.addTitle
        case .unknown: return String(localized: "Trigger")
        }
    }

    var symbol: String {
        switch type {
        case .event: return event.app?.symbol ?? type.symbol
        case .watch: return kind.symbol
        case .schedule, .webhook, .unknown: return type.symbol
        }
    }

    /// The trigger to send. Throws a readable error for arguments that are
    /// not a JSON object; the server checks the rest.
    func trigger() throws -> RoutineTrigger {
        var t = original ?? RoutineTrigger(type: type)
        t.type = type
        switch type {
        case .schedule:
            // The editor shows less than some schedules say, so one that was not touched is sent as it was.
            if let old = original?.schedule, ScheduleDraft(old) == schedule { break }
            t.schedule = schedule.schedule(timezone: original?.schedule?.timezone ?? TimeZone.current.identifier)
        case .webhook, .unknown:
            break
        case .event where event.app == nil:
            break
        case .event:
            if let what = event.missing(title) { throw AcornError(code: "invalid", message: what) }
            t.event = event.config
        case .watch:
            let trim = { (s: String) -> String? in
                let v = s.trimmingCharacters(in: .whitespacesAndNewlines)
                return v.isEmpty ? nil : v
            }
            var source = WatchSource(kind: kind)
            switch kind {
            case .url:
                source.url = trim(url)
                source.selector = trim(selector)
                source.contains = trim(contains)
            case .command:
                source.command = trim(command)
                source.contains = trim(contains)
            case .file:
                source.path = trim(path)
                source.contains = trim(contains)
            case .mcp:
                source.connectionId = trim(connectionId)
                source.tool = trim(tool)
                source.contains = trim(contains)
                if let text = trim(arguments) {
                    guard let data = text.data(using: .utf8),
                          let value = try? JSONDecoder().decode(JSONValue.self, from: data),
                          case .object = value else {
                        throw AcornError(code: "invalid", message: String(localized: "The tool arguments must be a JSON object, like {\"query\": \"invoice\"}."))
                    }
                    source.arguments = value
                }
            }
            // The same for the time between two checks.
            let old = original?.watch.flatMap { Self.minutes($0) == everyMinutes ? $0.everySeconds : nil }
            t.watch = WatchConfig(source: source, everySeconds: old ?? max(5, everyMinutes) * 60, postNoChanges: postNoChanges)
        }
        return t
    }

    private static func minutes(_ watch: WatchConfig) -> Int { max(WatchConfig.minimumSeconds, watch.everySeconds) / 60 }

    static func text(_ value: JSONValue) -> String? {
        let encoder = JSONEncoder()
        encoder.outputFormatting = [.prettyPrinted, .sortedKeys, .withoutEscapingSlashes]
        return (try? encoder.encode(value)).flatMap { String(data: $0, encoding: .utf8) }
    }
}

extension WatchKind {
    var addTitle: String {
        switch self {
        case .url: return String(localized: "Watch a web page")
        case .command: return String(localized: "Watch a command")
        case .file: return String(localized: "Watch a file or folder")
        case .mcp: return String(localized: "Watch a connection tool")
        }
    }

    var symbol: String {
        switch self {
        case .url: return "globe"
        case .command: return "terminal"
        case .file: return "doc.text.magnifyingglass"
        case .mcp: return "point.3.connected.trianglepath.dotted"
        }
    }
}

extension TriggerType {
    var symbol: String {
        switch self {
        case .schedule: return "calendar.badge.clock"
        case .webhook: return "arrow.down.right.circle"
        case .event: return "bolt"
        case .watch: return "eye"
        case .unknown: return "questionmark.circle"
        }
    }
}

extension RoutineTrigger {
    var symbol: String { event?.app?.symbol ?? watch?.source.kind.symbol ?? type.symbol }
}

/// The "Add trigger" menu of the routine editor.
struct AddTriggerMenu: View {
    var add: (TriggerDraft) -> Void

    var body: some View {
        Menu {
            Button("Schedule", systemImage: TriggerType.schedule.symbol) { add(TriggerDraft(type: .schedule)) }
            Button("Webhook", systemImage: TriggerType.webhook.symbol) { add(TriggerDraft(type: .webhook)) }
            Section("When something happens in") {
                ForEach([EventApp.email, .calendar, .github, .linear], id: \.self) { app in
                    Button(app == .email ? String(localized: "Mailbox") : app.addTitle, systemImage: app.symbol) { add(TriggerDraft(event: app)) }
                }
            }
            Divider()
            ForEach(WatchKind.allCases, id: \.self) { kind in
                Button(kind.addTitle, systemImage: kind.symbol) { add(TriggerDraft(type: .watch, kind: kind)) }
            }
        } label: {
            Label("Add Trigger", systemImage: "plus")
        }
        .menuStyle(.button)
        #if os(macOS)
        .buttonStyle(.acornSecondary(small: true)).menuIndicator(.hidden)
        .fixedSize()
        #endif
    }
}

/// The fields of one trigger in the routine editor.
struct TriggerFields: View {
    @Binding var draft: TriggerDraft
    var botId: String
    @Environment(AcornStore.self) private var store

    var body: some View {
        switch draft.type {
        case .schedule:
            ScheduleBuilder(draft: $draft.schedule)
        case .webhook:
            webhook
        case .event:
            EventTriggerFields(draft: $draft.event, botId: botId)
        case .watch:
            watch
        case .unknown:
            Text("This trigger was made by a newer Acorn. It stays as it is.").font(.acornCaption).foregroundStyle(AcornColor.inkSecondary)
        }
    }

    @ViewBuilder private var webhook: some View {
        if let info = draft.original?.webhook {
            LabeledContent("URL") {
                Text(store.webhookURL(info)).font(.acornMono).lineLimit(1).truncationMode(.middle).textSelection(.enabled)
            }
            Text("Open the routine to see the key and a curl example.").font(.acornCaption).foregroundStyle(AcornColor.inkTertiary)
        } else {
            Text("Another app or service starts this routine with a web request. You get the address and a secret key after you save.")
                .font(.acornCaption).foregroundStyle(AcornColor.inkSecondary)
        }
    }

    @ViewBuilder private var watch: some View {
        switch draft.kind {
        case .url:
            MonoField(String(localized: "Page"), text: $draft.url, prompt: "https://example.com/news")
                #if os(iOS)
                .keyboardType(.URL)
                #endif
            MonoField(String(localized: "Only this part"), text: $draft.selector, prompt: String(localized: "CSS selector (optional)"))
            containsField
        case .command:
            MonoField(String(localized: "Command"), text: $draft.command, prompt: "ls -l ~/inbox", multiline: true)
                .lineLimit(1...4)
            containsField
            Text("Runs in the bot's sandbox, without the model. The bot needs shell access.")
                .font(.acornCaption).foregroundStyle(AcornColor.inkTertiary)
        case .file:
            MonoField(String(localized: "Path"), text: $draft.path, prompt: "notes/todo.md")
            containsField
            Text("A file or folder in the bot's home folder. A folder is checked with what is in it.")
                .font(.acornCaption).foregroundStyle(AcornColor.inkTertiary)
        case .mcp:
            mcp
        }
        Stepper(value: $draft.everyMinutes, in: 5...1440, step: 5) {
            Text(draft.everyMinutes == 60 ? "Check every hour" : "Check every \(Self.minutes(draft.everyMinutes))")
        }
        Toggle("Post \u{201C}No changes\u{201D} in chat", isOn: $draft.postNoChanges).tint(AcornColor.moss)
        if draft.original?.state?.hasBaseline != true {
            Text("The first check only remembers what is there. Later checks start the routine when something changed.")
                .font(.acornCaption).foregroundStyle(AcornColor.inkTertiary)
        }
    }

    private var containsField: some View {
        TextField("Only lines with", text: $draft.contains, prompt: Text("Only lines with this text (optional)"))
            .autocorrectionDisabled()
            #if os(iOS)
            .textInputAutocapitalization(.never)
            #endif
    }

    @ViewBuilder private var mcp: some View {
        let connections = store.connections.filter { $0.botIds == nil || $0.botIds?.contains(botId) == true }
        if connections.isEmpty {
            Text("This bot has no connections. Add one under Connections first.")
                .font(.acornCaption).foregroundStyle(AcornColor.inkSecondary)
        } else {
            PopUpPicker(String(localized: "Connection"), selection: $draft.connectionId) {
                Text("Choose…").tag("")
                ForEach(connections) { Text($0.name).tag($0.id) }
            }
            let tools = connections.first { $0.id == draft.connectionId }?.tools ?? []
            PopUpPicker(String(localized: "Tool"), selection: $draft.tool) {
                Text("Choose…").tag("")
                ForEach(tools, id: \.name) { Text($0.name).tag($0.name) }
                if !draft.tool.isEmpty, !tools.contains(where: { $0.name == draft.tool }) { Text(draft.tool).tag(draft.tool) }
            }
            .disabled(draft.connectionId.isEmpty)
            MonoField(String(localized: "Arguments"), text: $draft.arguments, prompt: "{\"query\": \"invoice\"} (optional)", multiline: true)
                .lineLimit(1...5)
            containsField
            Text("Each check calls the tool with the bot's approval rules.")
                .font(.acornCaption).foregroundStyle(AcornColor.inkTertiary)
        }
    }

    static func minutes(_ m: Int) -> String {
        if m % 60 == 0 { return m == 60 ? String(localized: "1 hour") : String(localized: "\(m / 60) hours") }
        if m > 60 { return String(localized: "\(m / 60) h \(m % 60) min") }
        return String(localized: "\(m) minutes")
    }
}

/// A labelled field whose value is code (an address, a command, JSON): only
/// the value is in the mono font, the label stays like the other rows.
struct MonoField: View {
    var label: String
    @Binding var text: String
    var prompt: String
    var multiline = false

    init(_ label: String, text: Binding<String>, prompt: String, multiline: Bool = false) {
        self.label = label
        _text = text
        self.prompt = prompt
        self.multiline = multiline
    }

    var body: some View {
        LabeledContent(label) {
            TextField(label, text: $text, prompt: Text(prompt), axis: multiline ? .vertical : .horizontal)
                .labelsHidden()
                .font(.acornMono)
                .multilineTextAlignment(.trailing)
                .autocorrectionDisabled()
                #if os(iOS)
                .textInputAutocapitalization(.never)
                #endif
        }
    }
}
