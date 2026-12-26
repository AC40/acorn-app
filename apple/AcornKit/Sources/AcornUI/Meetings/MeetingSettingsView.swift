import AcornKit
import SwiftUI

/// Settings › Meetings.
struct MeetingSettingsView: View {
    @Environment(AcornStore.self) private var store
    @Environment(AppModel.self) private var app
    @State private var tried = false
    @State private var sheet: Sheet?
    @State private var working = false
    @State private var error: AcornError?
    @State private var removesJoiner = false
    @State private var disconnectsCal = false

    enum Sheet: String, Identifiable {
        case attendee, zoom, calendar, cal, elevenLabs, notesStyle
        var id: String { rawValue }
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 22) {
            if let setup = store.meetings.setup {
                joining(setup)
                bot(setup.settings)
                calendars(setup)
                notes(setup)
                #if os(macOS)
                thisMac(setup.settings)
                #endif
                storage(setup)
            } else if tried {
                EmptyStateView(symbol: "person.wave.2", title: String(localized: "The settings could not be read"),
                               message: store.meetings.setupError.map { [$0.message, $0.hint ?? ""].filter { !$0.isEmpty }.joined(separator: " ") } ?? "") {
                    Button("Try Again") { Task { await load() } }.buttonStyle(.acornSecondary(small: true))
                }
            } else {
                SkeletonRows(count: 5, avatar: false)
            }
        }
        .task { await load() }
        .sheet(item: $sheet) { s in
            Group {
                switch s {
                case .attendee: AttendeeSheet()
                case .zoom: ZoomKeysSheet(has: store.meetings.setup?.joiner.platforms.zoom == true)
                case .calendar: CalendarFeedSheet()
                case .cal: CalKeySheet()
                case .elevenLabs: ProviderKeySheet(id: "elevenlabs", kind: .elevenlabs, existing: store.providers.first { $0.kind == .elevenlabs })
                case .notesStyle: NotesStyleSheet(text: store.meetings.setup?.settings.notesStyle ?? "")
                }
            }
            .environment(store).environment(app)
        }
        .accessibilityIdentifier("settings.meetings.page")
    }

    private func load() async {
        await store.meetings.loadSetup()
        tried = true
    }

    private func set(_ p: MeetingSettingsPatch) { store.attempt { try await $0.meetings.update(p) } }

    private func run(_ work: @escaping () async throws -> Void) {
        working = true
        error = nil
        Task {
            do { try await work() } catch { self.error = AcornError.from(error) }
            working = false
        }
    }

    private func toggle(_ title: String, _ value: Bool, _ patch: @escaping (Bool) -> MeetingSettingsPatch) -> some View {
        Toggle(title, isOn: Binding(get: { value }, set: { set(patch($0)) })).labelsHidden().toggleStyle(.switch).tint(AcornColor.moss)
    }

    // MARK: Joining

    @ViewBuilder private func joining(_ setup: MeetingSetup) -> some View {
        let j = setup.joiner
        SettingsGroup(String(localized: "Joining calls"), footer: j.state == .ready ? nil : String(localized: "A bot joins with Attendee, a free program that runs on your own server. You can record on your own device without it.")) {
            joinerState(j)
            if let error {
                RowDivider()
                ErrorMessageView(error).padding(Space.m)
            }
            if j.state == .ready {
                RowDivider()
                SettingsRow(title: "Zoom", subtitle: j.platforms.zoom ? String(localized: "Keys are saved") : String(localized: "Zoom wants an app of your own. It takes about five minutes")) {
                    Button(j.platforms.zoom ? "Change…" : "Add Keys…") { sheet = .zoom }.buttonStyle(.acornSecondary(small: true)).accessibilityLabel("Zoom keys")
                }
            }
        }
        .animation(Motion.standard, value: j.state)
    }

    @ViewBuilder private func joinerState(_ j: MeetingJoiner) -> some View {
        switch j.state {
        case .notSetUp:
            VStack(alignment: .leading, spacing: 12) {
                stateHead("person.wave.2", AcornColor.inkSecondary, j.message.isEmpty ? String(localized: "Bots cannot join calls yet.") : j.message,
                          j.hint.isEmpty ? String(localized: "Set up the service once. Then a bot can join Google Meet, Teams, Zoom and Webex and take notes.") : j.hint)
                if !j.canInstall, !j.command.isEmpty {
                    CommandLineBox(command: j.command)
                }
                HStack(spacing: 8) {
                    if j.canInstall {
                        Button("Set Up") { run { try await store.meetings.installJoiner() } }.buttonStyle(.acornPrimary(small: true)).disabled(working).accessibilityIdentifier("meetings.setup")
                    }
                    Button("Use an Attendee I Have…") { sheet = .attendee }.buttonStyle(.acornSecondary(small: true))
                }
            }
            .padding(Space.m)
        case .installing:
            VStack(alignment: .leading, spacing: 12) {
                stateHead("arrow.down", AcornColor.accent, String(localized: "Setting up"), (j.step?.isEmpty == false ? j.step : nil) ?? String(localized: "This takes a few minutes. You can close Settings."))
                ProgressLine(value: j.progress ?? 0)
                    .accessibilityElement().accessibilityLabel("Progress").accessibilityValue("\(Int((j.progress ?? 0) * 100)) percent")
            }
            .padding(Space.m)
        case .ready:
            HStack(alignment: .top, spacing: 8) {
                stateHead("checkmark", AcornColor.moss, j.message.isEmpty ? String(localized: "Ready") : j.message, readyWords(j))
                Spacer(minLength: 0)
                // Ready with a hint: a newer version is there.
                if j.own, j.canInstall, !j.hint.isEmpty {
                    Button("Update") { run { try await store.meetings.installJoiner() } }.buttonStyle(.acornSecondary(small: true)).disabled(working)
                        .accessibilityLabel("Update the service for joining calls")
                }
                Menu {
                    Button("Use Another Attendee…") { sheet = .attendee }
                    if j.own { Button("Set Up Again") { run { try await store.meetings.installJoiner() } } }
                    Divider()
                    Button("Remove…", role: .destructive) { removesJoiner = true }
                } label: { Image(systemName: "ellipsis") }
                .menuIndicator(.hidden).menuStyle(.button).buttonStyle(.acornIcon(size: 26)).fixedSize().fingerMenu()
                .accessibilityLabel("More for joining calls")
                .confirmationDialog("Remove the service for joining calls?", isPresented: $removesJoiner, titleVisibility: .visible) {
                    Button("Remove", role: .destructive) { run { try await store.meetings.removeJoiner() } }
                } message: {
                    Text("Bots can no longer join calls. Your meetings and their sound stay.")
                }
            }
            .padding(Space.m)
        case .unreachable, .error:
            VStack(alignment: .leading, spacing: 12) {
                stateHead("exclamationmark", AcornColor.rust, j.message.isEmpty ? (j.state == .unreachable ? String(localized: "The service does not answer.") : String(localized: "The setup did not work.")) : j.message, j.hint)
                if !j.canInstall, !j.command.isEmpty { CommandLineBox(command: j.command) }
                HStack(spacing: 8) {
                    Button("Check Again") { run { await store.meetings.loadSetup() } }.buttonStyle(.acornSecondary(small: true)).disabled(working)
                    if j.canInstall { Button("Set Up Again") { run { try await store.meetings.installJoiner() } }.buttonStyle(.acornSecondary(small: true)).disabled(working) }
                    if !j.own { Button("Change Address…") { sheet = .attendee }.buttonStyle(.acornSecondary(small: true)) }
                }
            }
            .padding(Space.m)
        }
    }

    private func stateHead(_ symbol: String, _ tint: Color, _ title: String, _ words: String) -> some View {
        HStack(alignment: .top, spacing: Space.m) {
            SymbolTile(symbol, tint: tint)
            VStack(alignment: .leading, spacing: 2) {
                Text(title).font(.acornBody).foregroundStyle(AcornColor.ink)
                if !words.isEmpty { Text(words).font(.acornCaption).foregroundStyle(AcornColor.inkSecondary).fixedSize(horizontal: false, vertical: true) }
            }
        }
        .accessibilityElement(children: .combine)
    }

    private func readyWords(_ j: MeetingJoiner) -> String {
        var names: [String] = []
        if j.platforms.meet { names.append("Google Meet") }
        if j.platforms.teams { names.append("Teams") }
        if j.platforms.zoom { names.append("Zoom") }
        if j.platforms.webex { names.append("Webex") }
        var out = names.isEmpty ? "" : names.allOf + ". "
        if j.seats.total > 0 {
            out += j.seats.total == 1 ? String(localized: "One call at a time") : String(localized: "Up to \(j.seats.total) calls at a time")
            if j.seats.busy > 0 { out += String(localized: ", \(j.seats.busy) now") }
            out += "."
        }
        if !j.hint.isEmpty { out += " " + j.hint }
        if !j.own, let host = j.url.flatMap({ URL(string: $0)?.host() }) { out += " " + String(localized: "On \(host).") }
        return out.trimmingCharacters(in: .whitespaces)
    }

    // MARK: The bot

    private func bot(_ s: MeetingSettings) -> some View {
        let botId = store.bot(s.botId)?.id ?? store.notesBotId
        let name = store.bot(botId)?.name ?? String(localized: "The bot")
        return SettingsGroup(String(localized: "In the call")) {
            SettingsRow(title: String(localized: "Bot for meetings"), subtitle: String(localized: "It joins, writes the notes and tells you when they are ready")) {
                PopUpPicker(String(localized: "Bot for meetings"), selection: Binding(get: { botId }, set: { set(.init(botId: $0)) })) {
                    ForEach(store.bots) { Text($0.name).tag($0.id) }
                }
            }
            RowDivider()
            SavedTextRow(title: String(localized: "Name in the call"), subtitle: String(localized: "What the others see"), prompt: String(localized: "\(name) · notetaker"), value: s.joinName) { set(.init(joinName: $0)) }
            RowDivider()
            SavedTextRow(title: String(localized: "Message when joining"), subtitle: String(localized: "The bot writes it in the chat of the call"), prompt: String(localized: "None"), value: s.announce) { set(.init(announce: $0)) }
            RowDivider()
            SettingsRow(title: String(localized: "Wait to be let in"), subtitle: String(localized: "Then the bot gives up")) {
                PopUpPicker(String(localized: "Wait to be let in"), selection: Binding(get: { s.waitMinutes }, set: { set(.init(waitMinutes: $0)) })) {
                    ForEach(Set([5, 10, 15, 30, 60, s.waitMinutes]).sorted(), id: \.self) { Text("\($0) minutes").tag($0) }
                }
            }
        }
    }

    // MARK: Calendars

    private func calendars(_ setup: MeetingSetup) -> some View {
        let s = setup.settings
        return SettingsGroup(String(localized: "Calendars"), footer: String(localized: "Calls with a link in these calendars show up in Meetings. Calendars of a Mac or iPhone come in when it shares its calendar with your bots.")) {
            SettingsRow(title: String(localized: "Join calendar meetings"), subtitle: s.autoJoin ? String(localized: "A bot goes to each call. You can skip one in Meetings") : String(localized: "Off: you send the bot yourself")) {
                toggle(String(localized: "Join calendar meetings"), s.autoJoin) { .init(autoJoin: $0) }
            }
            if s.autoJoin {
                RowDivider()
                SettingsRow(title: String(localized: "Which calls")) {
                    PopUpPicker(String(localized: "Which calls"), selection: Binding(get: { s.autoJoinOnly }, set: { set(.init(autoJoinOnly: $0)) })) {
                        Text("Only with other people").tag(MeetingSettings.JoinOnly.withOthers)
                        Text("All with a link").tag(MeetingSettings.JoinOnly.all)
                    }
                }
                .transition(.reveal)
            }
            ForEach(store.meetings.sources.filter { $0.kind != .feed }) { source in
                RowDivider()
                CalendarRow(source: source, remove: nil)
            }
            ForEach(setup.feeds) { feed in
                RowDivider()
                CalendarRow(source: feed) { store.attempt { try await $0.meetings.removeFeed(feed.id) } }
            }
            RowDivider()
            SettingsRow(title: String(localized: "Calendar address"), subtitle: String(localized: "Google, Outlook and others give each calendar an address")) {
                Button("Add…") { sheet = .calendar }.buttonStyle(.acornSecondary(small: true)).accessibilityLabel("Add a calendar address").accessibilityIdentifier("meetings.addCalendar")
            }
            RowDivider()
            SettingsRow(title: "Cal.com", subtitle: setup.cal.problem?.words ?? (setup.cal.connected ? String(localized: "Connected. Recordings of Cal.com calls come in by themselves") : String(localized: "Brings in your bookings and the recordings of Cal.com calls"))) {
                if setup.cal.connected {
                    Button("Disconnect…") { disconnectsCal = true }.buttonStyle(.acornSecondary(small: true))
                        .confirmationDialog("Disconnect Cal.com?", isPresented: $disconnectsCal, titleVisibility: .visible) {
                            Button("Disconnect", role: .destructive) { store.attempt { try await $0.meetings.disconnectCal() } }
                        } message: {
                            Text("New Cal.com calls no longer come in by themselves. Meetings you have stay.")
                        }
                } else {
                    Button("Connect…") { sheet = .cal }.buttonStyle(.acornSecondary(small: true)).accessibilityLabel("Connect Cal.com")
                }
            }
        }
        .animation(Motion.standard, value: s.autoJoin)
        .animation(Motion.standard, value: setup.feeds)
    }

    // MARK: Notes

    private func notes(_ setup: MeetingSetup) -> some View {
        let s = setup.settings
        let languages = VoiceSettingsRows.languages
        return SettingsGroup(String(localized: "Transcript and notes")) {
            SettingsRow(title: String(localized: "Transcription"), subtitle: transcriberWords(setup.transcriber)) {
                if setup.transcriber.state == .needsKey {
                    Button("Add Key…") { sheet = .elevenLabs }.buttonStyle(.acornSecondary(small: true)).accessibilityLabel("Add the ElevenLabs key")
                }
            }
            RowDivider()
            SettingsRow(title: String(localized: "Spoken language"), subtitle: String(localized: "“Detect” also handles calls in two languages")) {
                PopUpPicker(String(localized: "Spoken language"), selection: Binding(get: { s.language }, set: { set(.init(language: $0)) })) {
                    ForEach(languages, id: \.code) { Text($0.name).tag($0.code) }
                    if !languages.contains(where: { $0.code == s.language }) { Text(s.language.uppercased()).tag(s.language) }
                }
            }
            RowDivider()
            SettingsRow(title: String(localized: "Write notes after a meeting"), subtitle: String(localized: "A summary, notes and the actions")) {
                toggle(String(localized: "Write notes after a meeting"), s.writeNotes) { .init(writeNotes: $0) }
            }
            RowDivider()
            SettingsRow(title: String(localized: "All bots can read all calls"), subtitle: s.allBotsRead ? String(localized: "Every bot can look things up in every call") : String(localized: "Off: a bot reads only the calls it took notes of")) {
                toggle(String(localized: "All bots can read all calls"), s.allBotsRead) { .init(allBotsRead: $0) }
            }
            if s.writeNotes {
                RowDivider()
                SettingsRow(title: String(localized: "Your wishes for the notes"), subtitle: s.notesStyle.isEmpty ? String(localized: "For example: short, in German, decisions first") : s.notesStyle) {
                    Button(s.notesStyle.isEmpty ? "Add…" : "Edit…") { sheet = .notesStyle }.buttonStyle(.acornSecondary(small: true)).accessibilityLabel("Edit your wishes for the notes")
                }
                .transition(.reveal)
            }
        }
        .animation(Motion.standard, value: s.writeNotes)
    }

    private func transcriberWords(_ t: MeetingSetup.Transcriber) -> String {
        if !t.message.isEmpty { return t.message }
        return switch t.state {
        case .ready: String(localized: "ElevenLabs writes down who said what")
        case .needsKey: String(localized: "ElevenLabs writes down who said what. It needs your key")
        case .off: String(localized: "Off")
        }
    }

    #if os(macOS)
    private func thisMac(_ s: MeetingSettings) -> some View {
        SettingsGroup(String(localized: "On the Mac")) {
            SettingsRow(title: String(localized: "Offer to take notes"), subtitle: String(localized: "Acorn asks when a call starts on this Mac. It never records by itself")) {
                toggle(String(localized: "Offer to take notes"), s.offerOnMac) { .init(offerOnMac: $0) }
            }
        }
    }
    #endif

    private func storage(_ setup: MeetingSetup) -> some View {
        SettingsGroup(String(localized: "Sound files")) {
            SettingsRow(title: String(localized: "Used on the server"), subtitle: setup.storage.meetings == 1 ? String(localized: "1 meeting") : String(localized: "\(setup.storage.meetings) meetings")) {
                Text(ByteCountFormatter.string(fromByteCount: Int64(setup.storage.bytes), countStyle: .file)).font(.acornCallout.monospacedDigit()).foregroundStyle(AcornColor.inkSecondary)
            }
            RowDivider()
            SettingsRow(title: String(localized: "Put sound into backups"), subtitle: String(localized: "Notes and transcripts are always in. Sound makes a backup much larger")) {
                toggle(String(localized: "Put sound into backups"), setup.settings.backUpAudio) { .init(backUpAudio: $0) }
            }
        }
    }
}

// MARK: - Rows

/// A command for the server's terminal, with a Copy button.
private struct CommandLineBox: View {
    var command: String
    var body: some View {
        HStack(alignment: .top, spacing: 8) {
            Text(command).font(.acornMono).foregroundStyle(AcornColor.ink).textSelection(.enabled).frame(maxWidth: .infinity, alignment: .leading)
            CopyButton(text: command)
        }
        .padding(.leading, 12).padding(.trailing, 6).padding(.vertical, 7)
        .acornSurface(AcornColor.sunken, radius: Radius.m)
    }
}

private struct CalendarRow: View {
    var source: MeetingCalendar
    var remove: (() -> Void)?
    var body: some View {
        SettingsRow(icon: source.kind == .device ? "laptopcomputer.and.iphone" : "calendar", iconTint: source.problem == nil ? AcornColor.sky : AcornColor.rust, title: source.name, subtitle: words) {
            if let remove {
                Button(action: remove) { Image(systemName: "xmark") }.buttonStyle(.acornIcon(size: 26)).help("Remove").accessibilityLabel("Remove \(source.name)")
            }
        }
    }
    private var words: String {
        if let p = source.problem { return p }
        guard let at = source.readAt else { return String(localized: "Not read yet") }
        return String(localized: "Read \(at.formatted(.relative(presentation: .named)))")
    }
}

/// A text that is saved with Return or when the field is left.
private struct SavedTextRow: View {
    var title: String
    var subtitle: String
    var prompt: String
    var value: String
    var save: (String) -> Void
    @State private var field = SavedText()
    @FocusState private var focused: Bool

    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            VStack(alignment: .leading, spacing: 2) {
                Text(title).font(.acornBody).foregroundStyle(AcornColor.ink)
                Text(subtitle).font(.acornCaption).foregroundStyle(AcornColor.inkSecondary)
            }
            TextField(title, text: $field.text, prompt: Text(prompt))
                .textFieldStyle(.plain).font(.acornBody).focused($focused)
                .padding(.horizontal, 10).padding(.vertical, 7)
                .acornSurface(AcornColor.sunken, radius: Radius.m, stroke: focused ? AcornColor.accent.opacity(0.5) : AcornColor.hairline)
                .onSubmit { focused = false }
        }
        .groupRow(vertical: Space.s + 2)
        .settingsMark(title)
        .onChange(of: value, initial: true) { _, v in field.load(v, isEditing: focused) }
        .onChange(of: focused) { _, now in if !now { commit() } }
        .onDisappear(perform: commit)
    }

    private func commit() { if let t = field.change { save(t) } }
}

// MARK: - Sheets

/// The shared frame of the small key sheets: a form, a button that waits, the error in words.
private struct KeySheet<Fields: View>: View {
    var title: String
    var height: CGFloat
    var confirm: String
    var ready: Bool
    var action: () async throws -> Void
    @ViewBuilder var fields: Fields
    @Environment(\.dismiss) private var dismiss
    @State private var working = false
    @State private var error: AcornError?

    var body: some View {
        SheetScaffold(title, size: CGSize(width: 500, height: height), confirm: SheetConfirm(working ? String(localized: "Checking…") : confirm, disabled: working || !ready, action: go)) {
            Form {
                fields
                if let error { Section { ErrorMessageView(error) } }
            }
            .formStyle(.grouped)
        }
    }

    private func go() {
        // What went wrong shows under the fields, where the keyboard is.
        Keyboard.dismiss()
        working = true
        error = nil
        Task {
            do {
                try await action()
                Haptics.success()
                dismiss()
            } catch { self.error = AcornError.from(error) }
            working = false
        }
    }
}

private extension View {
    /// Addresses and keys: no capitals, no corrections.
    func addressField() -> some View {
        autocorrectionDisabled()
        #if os(iOS)
            .textInputAutocapitalization(.never).keyboardType(.URL)
        #endif
    }
}

private struct AttendeeSheet: View {
    @Environment(AcornStore.self) private var store
    @State private var url = ""
    @State private var key = ""
    var body: some View {
        KeySheet(title: String(localized: "Use an Attendee You Have"), height: 360, confirm: String(localized: "Connect"), ready: !url.isEmpty && !key.isEmpty) {
            try await store.meetings.connectJoiner(url: url.trimmingCharacters(in: .whitespaces), apiKey: key.trimmingCharacters(in: .whitespaces))
        } fields: {
            Section {
                TextField("Address", text: $url, prompt: Text("https://attendee.example.com")).addressField()
                SecureField("API key", text: $key, prompt: Text("Paste")).font(.acornMono)
            } footer: {
                Text("Create the key in Attendee under API Keys. Your Acorn server must be able to reach the address.")
            }
        }
    }
}

private struct ZoomKeysSheet: View {
    var has: Bool
    @Environment(AcornStore.self) private var store
    @State private var id = ""
    @State private var secret = ""
    var body: some View {
        KeySheet(title: String(localized: "Zoom Keys"), height: 540, confirm: String(localized: "Save"), ready: !id.isEmpty && !secret.isEmpty) {
            try await store.meetings.setZoomKeys(clientId: id.trimmingCharacters(in: .whitespaces), clientSecret: secret.trimmingCharacters(in: .whitespaces))
        } fields: {
            Section {
                NumberedSteps([String(localized: "Open Zoom’s app page and sign in with your Zoom account."),
                               String(localized: "Choose Develop › Build App › General App."),
                               String(localized: "Under Features › Embed, turn on Meeting SDK."),
                               String(localized: "Copy Client ID and Client Secret from App Credentials to here.")])
                if let link = URL(string: "https://marketplace.zoom.us/develop/create") { Link("Open Zoom’s App Page", destination: link) }
            }
            Section {
                TextField("Client ID", text: $id, prompt: Text(has ? "Saved. Paste to replace" : "Paste")).font(.acornMono).addressField()
                SecureField("Client Secret", text: $secret, prompt: Text(has ? "Saved. Paste to replace" : "Paste")).font(.acornMono)
            } footer: {
                Text("This works for calls that your own Zoom account hosts. For calls of others, Zoom must approve your app first.")
            }
        }
    }
}

private struct CalendarFeedSheet: View {
    @Environment(AcornStore.self) private var store
    @State private var url = ""
    @State private var name = ""
    @State private var place = Place.google

    enum Place: String, CaseIterable {
        case google, outlook, other
        var title: String { switch self { case .google: "Google"; case .outlook: "Outlook"; case .other: String(localized: "Other") } }
        var steps: [String] {
            switch self {
            case .google: [String(localized: "Open Google Calendar in a browser, then Settings."), String(localized: "Choose your calendar on the left."), String(localized: "Copy “Secret address in iCal format”, at the bottom of the page.")]
            case .outlook: [String(localized: "Open Outlook in a browser, then Settings › Calendar › Shared calendars."), String(localized: "Under “Publish a calendar”, choose your calendar and “Can view all details”."), String(localized: "Choose Publish and copy the ICS link.")]
            case .other: [String(localized: "Look in your calendar’s settings for sharing or publishing."), String(localized: "Copy the address that ends in .ics or starts with webcal.")]
            }
        }
    }

    var body: some View {
        KeySheet(title: String(localized: "Add a Calendar"), height: 520, confirm: String(localized: "Add"), ready: !url.trimmingCharacters(in: .whitespaces).isEmpty) {
            let n = name.trimmingCharacters(in: .whitespaces)
            try await store.meetings.addFeed(url: url.trimmingCharacters(in: .whitespacesAndNewlines), name: n.isEmpty ? nil : n)
        } fields: {
            Section {
                SegmentedChoice(String(localized: "Calendar"), selection: $place, options: Place.allCases) { $0.title }
                NumberedSteps(place.steps)
            } header: { Text("Where to find the address") }
            Section {
                TextField("Address", text: $url, prompt: Text("https://…/basic.ics")).addressField()
                TextField("Name", text: $name, prompt: Text("Work"))
            } footer: {
                Text("Who has this address can read the calendar. It stays on your server.")
            }
        }
    }
}

private struct CalKeySheet: View {
    @Environment(AcornStore.self) private var store
    @State private var key = ""
    @State private var url = ""
    var body: some View {
        KeySheet(title: String(localized: "Connect Cal.com"), height: 380, confirm: String(localized: "Connect"), ready: !key.isEmpty) {
            let u = url.trimmingCharacters(in: .whitespaces)
            try await store.meetings.connectCal(apiKey: key.trimmingCharacters(in: .whitespaces), url: u.isEmpty ? nil : u)
        } fields: {
            Section {
                SecureField("API key", text: $key, prompt: Text("cal_…")).font(.acornMono)
                TextField("Address", text: $url, prompt: Text("Only for a Cal.com of your own")).addressField()
            } footer: {
                Text("Create the key in Cal.com under Settings › Developer › API keys.")
            }
        }
    }
}

private struct NotesStyleSheet: View {
    @State var text: String
    @Environment(AcornStore.self) private var store
    var body: some View {
        KeySheet(title: String(localized: "Your Wishes for the Notes"), height: 380, confirm: String(localized: "Save"), ready: true) {
            try await store.meetings.update(.init(notesStyle: text.trimmingCharacters(in: .whitespacesAndNewlines)))
        } fields: {
            Section {
                TextField("Your wishes", text: $text, prompt: Text("Short, in German, decisions first"), axis: .vertical).lineLimit(5...12).labelsHidden()
            } footer: {
                Text("Say it in your own words. It counts for every new meeting.")
            }
        }
    }
}
