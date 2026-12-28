import AcornKit
import SwiftUI
import UniformTypeIdentifiers

// A bot as a file: giving one away, and taking one from somebody else. Both
// show everything first.

/// The import sheet, with the file it was opened for.
public struct BotFilePick: Identifiable, Hashable, Sendable {
    /// Nil: the user chooses it in the sheet.
    public var url: URL?
    public var id: String { url?.absoluteString ?? "" }

    static let type = UTType(filenameExtension: BotFile.ending) ?? .data
}

/// Takes a bot file that is dropped on a list of bots.
struct BotFileDrop: ViewModifier {
    @Environment(AppModel.self) private var app
    @Environment(AcornStore.self) private var store
    @State private var targeted = false

    func body(content: Content) -> some View {
        content
            .dropDestination(for: URL.self) { urls, _ in
                guard store.maySetUp, let file = urls.first(where: BotFile.fits) else { return false }
                app.importingBot = BotFilePick(url: file)
                return true
            } isTargeted: { targeted = $0 && store.maySetUp }
            .overlay { if targeted { ImportDropHint(symbol: "square.and.arrow.down", text: String(localized: "Drop a bot file")) } }
            .animation(Motion.quick, value: targeted)
    }
}

/// A row with a switch, as in Access.
private struct BotFileSwitch: View {
    var icon: String?
    var tint = AcornColor.accent
    var title: String
    var subtitle: String?
    @Binding var isOn: Bool

    var body: some View {
        SettingsRow(icon: icon, iconTint: tint, title: title, subtitle: subtitle) {
            Toggle(title, isOn: $isOn).labelsHidden().toggleStyle(.switch).tint(AcornColor.moss)
        }
    }
}

extension Binding where Value == Set<String> {
    /// A switch for one of them.
    fileprivate func has(_ id: String) -> Binding<Bool> {
        Binding<Bool>(get: { wrappedValue.contains(id) }, set: { if $0 { wrappedValue.insert(id) } else { wrappedValue.remove(id) } })
    }
}

// MARK: - Giving one away

struct ShareBotSheet: View {
    var botId: String
    @Environment(AcornStore.self) private var store
    @Environment(\.dismiss) private var dismiss
    @State private var share: BotShare?
    @State private var choice = BotShareChoice()
    @State private var working = false
    @State private var error: AcornError?

    var body: some View {
        let bot = store.bot(botId)
        SheetScaffold(String(localized: "Share \(bot?.name ?? String(localized: "Bot"))"), size: CGSize(width: 580, height: 640), cancelTitle: cancelTitle,
                      confirm: SheetConfirm(confirmTitle, disabled: share == nil || working, action: save)) {
            ScrollView {
                VStack(alignment: .leading, spacing: 20) {
                    if let bot { header(bot) }
                    if let error { ErrorMessageView(error, retry: share == nil ? { Task { await load() } } : nil) }
                    if let share { parts(share) } else if error == nil { SkeletonRows(count: 5, avatar: false) }
                }
                .padding(20)
                .frame(maxWidth: .infinity, alignment: .leading)
            }
            .background(AcornColor.page)
        }
        .task { await load() }
        .interactiveDismissDisabled(working)
        .accessibilityIdentifier("bot.share")
    }

    private var confirmTitle: String {
        #if os(macOS)
        working ? String(localized: "Saving…") : String(localized: "Save File…")
        #else
        working ? String(localized: "Preparing…") : String(localized: "Share")
        #endif
    }
    private var cancelTitle: String {
        #if os(macOS)
        String(localized: "Cancel")
        #else
        String(localized: "Done") // the share sheet lies over this one, which stays
        #endif
    }

    private func header(_ bot: Bot) -> some View {
        HStack(spacing: 14) {
            BlobView(avatar: bot.avatar, animated: false).frame(width: 52, height: 52).accessibilityHidden(true)
            Text("A file with what \(bot.name) is: its look, role, instructions and approvals. Whoever opens it gets a bot like this one. Chats, memories, sign-ins and the values of secrets are never in it.")
                .font(.acornCallout).foregroundStyle(AcornColor.inkSecondary)
                .fixedSize(horizontal: false, vertical: true)
        }
    }

    @ViewBuilder private func parts(_ share: BotShare) -> some View {
        findings(share)
        if !share.routines.isEmpty {
            SettingsGroup(String(localized: "Routines"), footer: String(localized: "They are turned off in the new bot until somebody turns them on.")) {
                ForEach(Array(share.routines.enumerated()), id: \.element.id) { i, r in
                    if i > 0 { RowDivider(inset: 12) }
                    BotFileSwitch(title: r.name, subtitle: store.routines.first { $0.id == r.id }?.scheduleText ?? r.when, isOn: $choice.routines.has(r.id))
                }
            }
        }
        if !share.skills.isEmpty {
            SettingsGroup(String(localized: "Skills"), footer: String(localized: "With all their files.")) {
                ForEach(Array(share.skills.enumerated()), id: \.element.id) { i, s in
                    if i > 0 { RowDivider(inset: 12) }
                    BotFileSwitch(title: "$" + s.name, subtitle: Self.about(s), isOn: $choice.skills.has(s.name))
                }
            }
        }
        if !share.pages.isEmpty {
            SettingsGroup(String(localized: "Pages"), footer: String(localized: "The text as it is now.")) {
                ForEach(Array(share.pages.enumerated()), id: \.element.id) { i, p in
                    if i > 0 { RowDivider(inset: 12) }
                    BotFileSwitch(title: p.title, isOn: $choice.pages.has(p.id))
                }
            }
        }
        if !share.connections.isEmpty || !share.secrets.isEmpty {
            SettingsGroup(String(localized: "What it needs"), footer: String(localized: "Only these names are in the file.")) {
                if !share.connections.isEmpty { SettingsRow(icon: "puzzlepiece.extension", iconTint: AcornColor.plum, title: String(localized: "Connections"), subtitle: share.connections.joined(separator: ", ")) }
                if !share.connections.isEmpty && !share.secrets.isEmpty { RowDivider() }
                if !share.secrets.isEmpty { SettingsRow(icon: "key", iconTint: AcornColor.amber, title: String(localized: "Secrets"), subtitle: share.secrets.joined(separator: ", ")) }
            }
        }
        if !share.leftOut.isEmpty {
            VStack(alignment: .leading, spacing: 6) {
                ForEach(share.leftOut, id: \.self) { CautionNote(text: $0, symbol: "info.circle.fill", tint: AcornColor.inkTertiary) }
            }
        }
    }

    /// First, since it is what the user should look at.
    @ViewBuilder private func findings(_ share: BotShare) -> some View {
        let found = share.findings(for: choice)
        let texts = found.filter { !$0.isInSkill }, skills = found.filter(\.isInSkill)
        if !texts.isEmpty {
            SettingsGroup(String(localized: "Looks private"), footer: String(localized: "Acorn finds these by their form and can miss something. Read the texts yourself before you share them.")) {
                FindingRows(findings: texts)
                RowDivider(inset: 12)
                BotFileSwitch(title: String(localized: "Take these out"), subtitle: choice.keepPrivate ? String(localized: "They stay in the texts. Values of your secrets are still taken out.") : String(localized: "The file says “[mail address]” and the like in their place."),
                          isOn: Binding(get: { !choice.keepPrivate }, set: { choice.keepPrivate = !$0 }))
            }
        }
        if !skills.isEmpty {
            SettingsGroup(String(localized: "Looks like a secret in a skill"), footer: String(localized: "Acorn does not change the files of a skill. Leave the skill out, or put the secret in the vault first.")) {
                FindingRows(findings: skills)
            }
        }
    }

    static func about(_ s: BotShare.Skill) -> String {
        let files = s.files == 1 ? String(localized: "1 file") : String(localized: "\(s.files) files")
        let programs = s.programs == 0 ? "" : s.programs == 1 ? String(localized: ", 1 program") : String(localized: ", \(s.programs) programs")
        return files + programs + (s.used ? ". \(Self.usedNote)" : "")
    }
    private static let usedNote = String(localized: "The bot’s texts name it.")

    private func load() async {
        error = nil
        do {
            let found = try await store.api.botShare(botId)
            // What the bot does and what its texts name; pages only when chosen.
            choice = BotShareChoice(routines: Set(found.routines.map(\.id)), skills: Set(found.skills.filter(\.used).map(\.name)))
            share = found
        } catch { self.error = AcornError.from(error) }
    }

    private func save() {
        guard let share, !working else { return }
        working = true
        error = nil
        Task {
            do {
                let data = try await store.api.shareBot(botId, choice)
                let file = try FileExport.temporaryFile(data, name: share.fileName.isEmpty ? "Bot.\(BotFile.ending)" : share.fileName)
                #if os(macOS)
                dismiss() // the panel is a window of its own
                #endif
                // The sheet may be gone by then, so the window under it says what went wrong.
                do { try await FileExport.saveOrShare(file) } catch { store.report(error) }
            } catch { self.error = AcornError.from(error) }
            working = false
        }
    }
}

/// What looks private, and where it stands.
private struct FindingRows: View {
    var findings: [BotShare.Finding]
    @State private var all = false
    private static let first = 6

    var body: some View {
        let shown = all || findings.count <= Self.first + 1 ? findings : Array(findings.prefix(Self.first))
        ForEach(Array(shown.enumerated()), id: \.offset) { i, f in
            if i > 0 { RowDivider() }
            SettingsRow(icon: f.kind.symbol, iconTint: f.kind == .secret ? AcornColor.rust : AcornColor.amber, title: f.text, subtitle: "\(f.kind.title) · \(f.where)")
        }
        if shown.count < findings.count {
            RowDivider(inset: 12)
            FoldRow(title: String(localized: "Show \(findings.count - shown.count) More"), inset: 12) { Motion.toggle(opening: true) { all = true } }
        }
    }
}

extension BotShare.Finding.Kind {
    var title: String {
        switch self {
        case .secret: String(localized: "Secret")
        case .mail: String(localized: "Mail address")
        case .phone: String(localized: "Phone number")
        case .address: String(localized: "Address")
        case .server: String(localized: "Server")
        }
    }
    var symbol: String {
        switch self {
        case .secret: "key"
        case .mail: "envelope"
        case .phone: "phone"
        case .address: "mappin"
        case .server: "server.rack"
        }
    }
}

// MARK: - Taking one

struct ImportBotSheet: View {
    var pick: BotFilePick
    /// It is there; the sheet closes.
    var done: () -> Void = {}
    @Environment(AppModel.self) private var app
    @Environment(AcornStore.self) private var store
    @Environment(\.dismiss) private var dismiss
    @State private var offer: BotImport?
    @State private var yes = BotInstall(name: "")
    @State private var opening: Task<Void, Never>?
    @State private var choosing = false
    @State private var targeted = false
    @State private var installing = false
    @State private var error: AcornError?
    @State private var source: Source
    @State private var address = ""
    @State private var answer = ""

    init(pick: BotFilePick, done: @escaping () -> Void = {}, source: Source = .file) {
        self.pick = pick
        self.done = done
        _source = State(initialValue: source)
    }

    /// Where a bot comes from.
    enum Source: CaseIterable {
        /// A bot file of Acorn, or the export of a Hermes agent.
        case file
        /// A bot of Grok (its marketplace page or its share link), or a Hermes agent on GitHub.
        case link
        /// Any bot, which describes itself.
        case ask

        var title: String {
            switch self {
            case .file: String(localized: "File")
            case .link: String(localized: "Link")
            case .ask: String(localized: "Ask the Bot")
            }
        }
    }

    private var confirm: SheetConfirm? {
        if offer != nil {
            return SheetConfirm(installing ? String(localized: "Adding…") : String(localized: "Add Bot"), disabled: installing || yes.brain == nil || yes.name.trimmed.isEmpty, action: install)
        }
        let reading = opening != nil
        let title = reading ? String(localized: "Reading…") : String(localized: "Continue")
        switch source {
        case .file: return nil
        case .link: return SheetConfirm(title, disabled: reading || !BotFile.isAddress(address), action: readLink)
        case .ask: return SheetConfirm(title, disabled: reading || answer.trimmed.isEmpty, action: readAnswer)
        }
    }

    var body: some View {
        SheetScaffold(String(localized: "Import Bot"), size: CGSize(width: 620, height: 680), cancelDisabled: installing, confirm: confirm) {
            Group {
                if let offer {
                    BotFileReview(offer: offer, yes: $yes, error: error)
                } else if opening != nil {
                    SkeletonRows(count: 6, avatar: true).padding(20).frame(maxHeight: .infinity, alignment: .top)
                } else {
                    chooser
                }
            }
            .background(AcornColor.page)
        }
        .fileImporter(isPresented: $choosing, allowedContentTypes: [BotFilePick.type, .data]) { if case .success(let url) = $0 { open(url) } }
        .task { if offer == nil, let url = pick.url { open(url) } }
        .interactiveDismissDisabled(installing)
        .onDisappear {
            opening?.cancel()
            // Not wanted: the server need not keep it. After an import it is gone already.
            guard let id = offer?.id else { return }
            Task { [api = store.api] in try? await api.closeBotFile(id) }
        }
        .accessibilityIdentifier("bot.import")
    }

    private var chooser: some View {
        VStack(spacing: 0) {
            SegmentedChoice(String(localized: "Where the bot comes from"), selection: $source.animation(Motion.quick), options: Source.allCases, name: \.title)
                .frame(maxWidth: 380).padding(.horizontal, 20).padding(.top, 16).padding(.bottom, 4)
                .accessibilityIdentifier("bot.import.source")
            switch source {
            case .file: fromFile
            case .link: fromLink
            case .ask: fromBot
            }
        }
        .onChange(of: source) { error = nil }
    }

    private var fromFile: some View {
        VStack(spacing: 16) {
            if let error { ErrorMessageView(error) }
            EmptyStateView(symbol: "square.and.arrow.down", title: String(localized: "Choose a bot file"),
                           message: String(localized: "An Acorn bot (.acornbot) or the export of a Hermes agent (.tar.gz). You can review everything before adding the bot.")) {
                Button("Choose File…") { choosing = true }.buttonStyle(.acornPrimary(small: true)).accessibilityIdentifier("bot.import.choose")
            }
            .frame(maxHeight: .infinity)
        }
        .padding(20)
        .frame(maxWidth: .infinity, maxHeight: .infinity)
        .contentShape(Rectangle())
        .dropDestination(for: URL.self) { urls, _ in
            guard let url = urls.first(where: \.isFileURL) else { return false }
            open(url)
            return true
        } isTargeted: { targeted = $0 }
        .overlay { if targeted { ImportDropHint(symbol: "square.and.arrow.down", text: String(localized: "Drop a bot file")) } }
        .animation(Motion.quick, value: targeted)
    }

    private var fromLink: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 20) {
                if let error { ErrorMessageView(error) }
                SettingsGroup(String(localized: "Address"), footer: String(localized: "A bot in the Grok marketplace, the link of a shared Grok Bot, or a Hermes agent on GitHub. Acorn reads what is public there. You can review everything before adding the bot.")) {
                    TextField("Address", text: $address, prompt: Text(verbatim: "grok.com/marketplace/bots/…"))
                        .textFieldStyle(.plain).font(.acornBody).autocorrectionDisabled()
                        #if os(iOS)
                        .textInputAutocapitalization(.never)
                        .keyboardType(.URL)
                        #endif
                        .onSubmit { if BotFile.isAddress(address), opening == nil { readLink() } }
                        .groupRow(vertical: 12)
                        .accessibilityIdentifier("bot.import.address")
                }
            }
            .padding(20)
            .frame(maxWidth: .infinity, alignment: .leading)
        }
    }

    /// Ask the bot, paste its answer: as for memories (`MemoryImportSheet`).
    private var fromBot: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 20) {
                Text("Works with any bot: Grok Bot, Hermes, ChatGPT and others. The bot describes itself, and you can review everything before adding it.")
                    .font(.acornCallout).foregroundStyle(AcornColor.inkSecondary).fixedSize(horizontal: false, vertical: true)
                if let error { ErrorMessageView(error) }
                SettingsGroup(String(localized: "1. Ask the bot")) {
                    FoldingText(BotImportText.question, lines: 4).font(.acornCallout).foregroundStyle(AcornColor.ink)
                        .frame(maxWidth: .infinity, alignment: .leading).groupRow(vertical: 12)
                    RowDivider(inset: 0)
                    SettingsRow(title: String(localized: "Send it this message"), subtitle: String(localized: "In the app where the bot is now.")) {
                        CopyButton(text: BotImportText.question, title: String(localized: "Copy")).buttonStyle(.acornSecondary(small: true))
                            .accessibilityIdentifier("bot.import.copy")
                    }
                }
                SettingsGroup(String(localized: "2. Bring its answer here")) {
                    TextEditor(text: $answer)
                        .font(.acornBody).scrollContentBackground(.hidden).frame(height: 170).padding(8)
                        .overlay(alignment: .topLeading) {
                            if answer.isEmpty {
                                Text("Paste the answer").font(.acornBody).foregroundStyle(AcornColor.inkTertiary)
                                    .padding(.horizontal, 13).padding(.vertical, 8).allowsHitTesting(false).accessibilityHidden(true)
                            }
                        }
                        .accessibilityLabel("The answer of the bot")
                        .accessibilityIdentifier("bot.import.answer")
                }
            }
            .padding(20)
            .frame(maxWidth: .infinity, alignment: .leading)
        }
    }

    private func open(_ url: URL) {
        read {
            let data = try await Task.detached { try BotFile.data(of: url) }.value
            let found = try await Self.offer(in: data, api: $0)
            #if os(iOS)
            if Self.isCopyForAcorn(url) { try? FileManager.default.removeItem(at: url) }
            #endif
            return found
        }
    }

    private func readLink() {
        let address = address.trimmed
        read { api in try await Self.offer { try await api.openBotLink(address) } closing: { id in _ = try? await api.closeBotFile(id) } }
    }

    private func readAnswer() {
        let answer = answer
        read { api in try await Self.offer { try await api.openBotAnswer(answer) } closing: { id in _ = try? await api.closeBotFile(id) } }
    }

    /// Asks the server what is in a source, and shows it.
    private func read(_ ask: @escaping (APIClient) async throws -> BotImport?) {
        error = nil
        opening = Task {
            do {
                if let found = try await ask(store.api) { show(found) }
            } catch { self.error = AcornError.from(error) }
            opening = nil
        }
    }

    /// Nil when the sheet was closed meanwhile. The question goes on to its
    /// end then: only the answer has the id to tell the server that nobody
    /// wants this file.
    static func offer(in data: Data, api: APIClient) async throws -> BotImport? {
        try await offer { try await api.openBotFile(data) } closing: { id in _ = try? await api.closeBotFile(id) }
    }

    /// The same for any source: `ask` opens it, `closing` tells the server that
    /// nobody wants it.
    static func offer(_ ask: @escaping @Sendable () async throws -> BotImport, closing: @escaping @Sendable (String) async -> Void) async throws -> BotImport? {
        let found = try await Task { try await ask() }.value
        guard Task.isCancelled else { return found }
        await Task { await closing(found.id) }.value
        return nil
    }

    /// AirDrop and other apps leave a copy in this one folder of Acorn. A
    /// folder of the user can have the same name.
    static func isCopyForAcorn(_ url: URL, documents: URL = .documentsDirectory) -> Bool {
        url.deletingLastPathComponent().resolvingSymlinksInPath().path == documents.appending(path: "Inbox").resolvingSymlinksInPath().path
    }

    private func show(_ found: BotImport) {
        yes = BotInstall(name: found.name, brain: found.brainReady ? found.brain : NewBotSheet.firstBrain(store))
        withAnimation(Motion.standard) { offer = found }
    }

    private func install() {
        guard let offer, !installing else { return }
        installing = true
        error = nil
        var yes = yes
        yes.name = yes.name.trimmed
        // The review said that these take the place of others.
        yes.replace = Set((offer.skills?.skills ?? []).filter { $0.installed && yes.skills.contains($0.name) }.map(\.name))
        Task {
            do {
                let bot = try await store.installBot(offer, yes)
                Haptics.success()
                dismiss()
                done()
                app.root.open(bot: bot.id)
            } catch {
                withAnimation(Motion.standard) { self.error = AcornError.from(error) }
                Haptics.error()
            }
            installing = false
        }
    }
}

/// Everything in a bot file, and what of it the user wants. It is from a
/// stranger: what lets it do something is off until the user turns it on.
struct BotFileReview: View {
    var offer: BotImport
    @Binding var yes: BotInstall
    var error: AcornError?
    @Environment(AcornStore.self) private var store
    @State private var showsPicker = false
    @State private var reading: SkillReading?
    @State private var page: BotImport.Page?
    @State private var showsAllMemories = false
    /// How many memories show before "Show More".
    static let memoriesShown = 6

    var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 20) {
                if let error { ErrorMessageView(error) }
                header
                VStack(alignment: .leading, spacing: 8) {
                    CautionNote(text: String(localized: "Review instructions before adding. Only the permissions you enable below are granted."), symbol: "person.fill.questionmark", tint: AcornColor.inkTertiary)
                    if offer.loosened { CautionNote(text: String(localized: "Requested autonomous approvals. Set to “Balanced” instead for safety.")) }
                    ForEach(offer.notes, id: \.self) { CautionNote(text: $0) }
                }
                SettingsGroup(String(localized: "Instructions")) {
                    FoldingText(offer.instructions.isEmpty ? String(localized: "None.") : offer.instructions, lines: 14)
                        .font(.acornBody).foregroundStyle(offer.instructions.isEmpty ? AcornColor.inkTertiary : AcornColor.ink)
                        .textSelection(.enabled)
                        .frame(maxWidth: .infinity, alignment: .leading).groupRow(vertical: 12)
                }
                memories
                brain
                access
                skills
                routines
                pages
            }
            .padding(20)
            .frame(maxWidth: .infinity, alignment: .leading)
        }
        .sheet(item: $reading) { r in
            SkillFileSheet(file: r.file) { try await store.api.skillImportFile(r.importId, skill: r.skill, path: r.file.path) }
        }
        .sheet(item: $page) { p in
            SkillFileSheet(file: SkillFile(path: p.title, size: p.size)) { SkillFileText(text: try await store.api.botFilePage(offer.id, name: p.name)) }
        }
    }

    private var header: some View {
        HStack(alignment: .top, spacing: 16) {
            BlobView(avatar: offer.avatar).frame(width: 72, height: 72).accessibilityHidden(true)
            VStack(alignment: .leading, spacing: 8) {
                TextField("Name", text: $yes.name, prompt: Text("Name"))
                    .textFieldStyle(.plain).font(.acornDisplay(22)).padding(10)
                    .acornSurface(radius: Radius.m)
                    .accessibilityIdentifier("bot.import.name")
                if !offer.role.isEmpty { Text(offer.role).font(.acornBody).foregroundStyle(AcornColor.inkSecondary).fixedSize(horizontal: false, vertical: true) }
                if let from = Self.origin(offer.source) {
                    Text(from).font(.acornCaption).foregroundStyle(AcornColor.inkTertiary).fixedSize(horizontal: false, vertical: true)
                        .accessibilityIdentifier("bot.import.origin")
                }
            }
        }
    }

    /// Where a bot from elsewhere comes from, and who made it. A file of Acorn
    /// needs no word.
    static func origin(_ source: BotImport.Source) -> String? {
        let author = source.author.flatMap { $0.isEmpty ? nil : $0 }
        switch source.kind {
        case .acorn: return nil
        case .hermes: return author.map { String(localized: "A Hermes agent, made by \($0)") } ?? String(localized: "A Hermes agent")
        case .grok: return author.map { String(localized: "A Grok Bot, made by \($0)") } ?? String(localized: "A Grok Bot")
        case .answer: return String(localized: "As the bot described itself")
        }
    }

    private var brain: some View {
        SettingsGroup(String(localized: "Brain"), footer: Self.brainNote(offer, name: offer.brain.map { store.shortModelName(for: $0) ?? store.sourceName(for: $0) })) {
            SettingsRow(icon: "brain", iconTint: AcornColor.plum, title: yes.brain == nil ? String(localized: "No brain is set up") : String(localized: "Brain"), subtitle: yes.brain == nil ? String(localized: "Set one up in Settings › Brains first.") : nil) {
                if let brain = yes.brain {
                    Button { showsPicker = true } label: { BrainChipLabel(brain: brain) }
                        .buttonStyle(.plain)
                        .popover(isPresented: $showsPicker) {
                            BrainPicker(current: brain) { yes.brain = $0 }.presentationCompactAdaptation(.sheet)
                        }
                }
            }
        }
    }

    static func brainNote(_ offer: BotImport, name: String?) -> String? {
        // Only a file of Acorn can name one.
        guard let name else { return offer.source.kind == .acorn ? String(localized: "No brain specified in file.") : nil }
        return offer.brainReady ? String(localized: "Created with \(name).") : String(localized: "Created with \(name) (not configured here). Choose another.")
    }

    /// With a list of websites the bot gets the internet only for those.
    static func detail(_ a: BotAbility, _ asked: BotPermissions) -> String {
        guard a == .network, asked.internet == .sites else { return a.detail }
        guard let sites = asked.sites, !sites.isEmpty else { return String(localized: "Every website only after you allowed it.") }
        let names = sites.count > 5 ? Array(sites.prefix(4)) + [String(localized: "\(sites.count - 4) more")] : sites
        return String(localized: "Only \(names.formatted(.list(type: .and))). It asks you before it opens another website.")
    }

    /// The abilities it asks for, then connections and secrets.
    @ViewBuilder private var access: some View {
        let abilities = BotAbility.allCases.filter { offer.permissions[$0] }
        if !abilities.isEmpty {
            SettingsGroup(String(localized: "Requested abilities")) {
                ForEach(Array(abilities.enumerated()), id: \.element) { i, a in
                    if i > 0 { RowDivider() }
                    BotFileSwitch(icon: a.symbol, tint: AcornColor.moss, title: a.title, subtitle: Self.detail(a, offer.permissions), isOn: $yes.permissions[a])
                }
            }
        }
        if !offer.connections.isEmpty {
            SettingsGroup(String(localized: "Connections")) { needs(offer.connections, icon: "puzzlepiece.extension", tint: AcornColor.plum, chosen: $yes.connections) }
        }
        if !offer.secrets.isEmpty {
            SettingsGroup(String(localized: "Secrets"), footer: String(localized: "A bot with both secrets and internet access could exfiltrate them. Grant only what’s needed.")) {
                needs(offer.secrets, icon: "key", tint: AcornColor.amber, chosen: $yes.secrets)
            }
        }
    }

    @ViewBuilder private func needs(_ all: [BotImport.Need], icon: String, tint: Color, chosen: Binding<Set<String>>) -> some View {
        ForEach(Array(all.enumerated()), id: \.offset) { i, n in
            if i > 0 { RowDivider() }
            if let id = n.id {
                BotFileSwitch(icon: icon, tint: tint, title: n.name, subtitle: Self.about(n), isOn: chosen.has(id))
            } else {
                SettingsRow(icon: icon, iconTint: AcornColor.inkTertiary, title: n.name, subtitle: Self.about(n))
            }
        }
    }

    static func about(_ n: BotImport.Need) -> String {
        if n.id == nil { return String(localized: "Requested, not configured yet.") }
        return n.asked ? String(localized: "Requested.") : String(localized: "Not requested, but shared with all bots.")
    }

    @ViewBuilder private var skills: some View {
        if let found = offer.skills, !found.skills.isEmpty || !found.problems.isEmpty {
            VStack(alignment: .leading, spacing: 10) {
                Text("Skills").acornSectionLabel()
                Text("A skill you add can be used by all your bots.").font(.acornCaption).foregroundStyle(AcornColor.inkSecondary)
                ForEach(found.skills) { s in
                    ImportSkillCard(skill: s, chosen: $yes.skills.has(s.name)) { reading = SkillReading(importId: found.id, skill: s.name, file: $0) }
                }
                ForEach(found.problems, id: \.self) { CautionNote(text: String(localized: "\($0.folder) cannot be installed: \($0.reason).")) }
            }
        }
    }

    /// What the bot knew where it was. A long list shows its first lines.
    @ViewBuilder private var memories: some View {
        if !offer.memories.isEmpty {
            let shown = showsAllMemories ? offer.memories : Array(offer.memories.prefix(Self.memoriesShown))
            SettingsGroup(String(localized: "What It Knows"), footer: String(localized: "Saved as memories of the bot. You can change them later.")) {
                BotFileSwitch(icon: "books.vertical.fill", tint: AcornColor.plum, title: offer.memories.count == 1 ? String(localized: "Add 1 memory") : String(localized: "Add its \(offer.memories.count) memories"), isOn: $yes.memories)
                ForEach(Array(shown.enumerated()), id: \.offset) { _, m in
                    RowDivider(inset: 12)
                    Text(m).font(.acornCallout).foregroundStyle(AcornColor.ink).textSelection(.enabled)
                        .fixedSize(horizontal: false, vertical: true)
                        .frame(maxWidth: .infinity, alignment: .leading).groupRow(vertical: 10)
                }
                if offer.memories.count > Self.memoriesShown, !showsAllMemories {
                    RowDivider(inset: 12)
                    FoldRow(title: String(localized: "Show \(offer.memories.count - Self.memoriesShown) More"), inset: 12) { Motion.toggle(opening: true) { showsAllMemories = true } }
                }
            }
        }
    }

    @ViewBuilder private var routines: some View {
        if !offer.routines.isEmpty {
            SettingsGroup(String(localized: "Routines"), footer: String(localized: "Imported disabled. Review before turning on.")) {
                BotFileSwitch(icon: "clock.arrow.circlepath", tint: AcornColor.sky, title: String(localized: "Add its routines"), isOn: $yes.routines)
                ForEach(Array(offer.routines.enumerated()), id: \.offset) { _, r in
                    RowDivider(inset: 12)
                    VStack(alignment: .leading, spacing: 4) {
                        Text(r.name).font(.acornBody).foregroundStyle(AcornColor.ink)
                        if !r.when.isEmpty { Text(r.when).font(.acornCaption).foregroundStyle(AcornColor.inkSecondary) }
                        FoldingText(r.prompt, lines: 4).font(.acornCallout).foregroundStyle(AcornColor.inkSecondary)
                        if let problem = r.problem { CautionNote(text: String(localized: "Skipped: \(problem).")) }
                    }
                    .frame(maxWidth: .infinity, alignment: .leading).groupRow(vertical: 12)
                }
            }
        }
    }

    @ViewBuilder private var pages: some View {
        if !offer.pages.isEmpty {
            SettingsGroup(String(localized: "Pages")) {
                BotFileSwitch(icon: "doc.richtext", tint: AcornColor.sky, title: String(localized: "Add its pages"), isOn: $yes.pages)
                ForEach(offer.pages) { p in
                    RowDivider(inset: 12)
                    Button { page = p } label: {
                        HStack {
                            Text(p.title).font(.acornBody).foregroundStyle(AcornColor.ink)
                            Spacer(minLength: 8)
                            Text(ByteCountFormatter.string(fromByteCount: Int64(p.size), countStyle: .file)).font(.acornMicro).foregroundStyle(AcornColor.inkTertiary)
                            RowChevron()
                        }
                        .groupRow(vertical: 12).contentShape(Rectangle())
                    }
                    .buttonStyle(.acornRow)
                }
            }
        }
    }
}
