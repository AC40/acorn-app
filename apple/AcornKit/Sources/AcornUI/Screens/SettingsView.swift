import CoreImage.CIFilterBuiltins
import SwiftUI

public enum SettingsSection: String, CaseIterable, Identifiable, Hashable, Sendable {
    case overview, access, connections, secrets, agents, rules
    case meetings, voice, channels, thisMac
    case appearance, notifications, shortcuts, appLock
    case server, phone, backup, deleted, about
    public var id: String { rawValue }

    public static var visible: [SettingsSection] {
        #if os(macOS)
        return allCases
        #else
        return allCases.filter { ![.thisMac, .phone, .shortcuts].contains($0) }
        #endif
    }

    /// The page this one is a part of. It has a row there, not in the list.
    public var parent: SettingsSection? {
        switch self {
        case .phone: .server
        case .deleted: .backup
        default: nil
        }
    }

    public var title: String {
        switch self {
        case .overview: "Overview"
        case .access: "Access"
        case .connections: "Connections"
        case .secrets: "Secrets"
        case .agents: "Brains"
        case .rules: "Approvals"
        case .meetings: "Meetings"
        case .voice: "Voice"
        case .channels: "Channels"
        case .thisMac: "Computer Use"
        case .appearance: "Appearance"
        case .notifications: "Notifications"
        case .shortcuts: "Shortcuts"
        case .appLock: "App Lock"
        case .server: "Server & Devices"
        case .phone: "iPhone"
        case .backup: "Backup & Storage"
        case .deleted: "Deleted"
        case .about: "About"
        }
    }

    /// One sentence under the title: what this page is for.
    public var purpose: String {
        switch self {
        case .overview: "What is on, for whom, and what needs you."
        case .access: "What each bot may use."
        case .connections: "Everything outside Acorn that your bots can work with."
        case .secrets: "Keys and passwords that bots use by name. No model ever sees the value."
        case .agents: "The models your bots think with, and how you pay for them."
        case .rules: "When a bot asks you first. Each bot also has its own level."
        case .meetings: "A bot joins your calls, writes them down, and makes the notes."
        case .voice: "Talk to your bots, dictate, and let them read to you."
        case .channels: "Talk to a bot from Telegram, or let it answer the mail sent to it."
        case .thisMac: "Let bots see this screen, click and type. You can stop them at any time."
        case .appearance: "How Acorn looks, and how much a chat shows."
        case .notifications: "What Acorn tells you, and how."
        case .shortcuts: "Every key, and the one that works in all apps."
        case .appLock: "Acorn asks who you are before it shows your chats."
        case .server: "Where your bots live, and the devices that can reach them."
        case .phone: "Put Acorn on your iPhone. It is not in the App Store; a free Apple account is enough."
        case .backup: "Copies of everything, and the room on the server."
        case .deleted: "Deleted things stay here for 30 days. A bot comes back with its chat, routines, memory and files."
        case .about: ""
        }
    }

    /// The settings of the page count for this device only.
    public var isLocal: Bool {
        switch self {
        case .appearance, .notifications, .shortcuts, .appLock, .thisMac: true
        default: false
        }
    }

    /// The colour of the section's icon tile.
    var tint: Color {
        switch self {
        case .overview, .about: AcornColor.accent
        case .agents, .connections, .meetings: AcornColor.plum
        case .voice, .notifications: AcornColor.rust
        case .channels, .appearance: AcornColor.sky
        case .secrets: AcornColor.amber
        case .access, .rules, .appLock, .phone, .backup: AcornColor.moss
        case .server, .thisMac, .shortcuts, .deleted: AcornColor.inkSecondary
        }
    }

    public var symbol: String {
        switch self {
        case .overview: "square.grid.2x2"
        case .access: "person.badge.key"
        case .server: "server.rack"
        case .agents: "brain"
        case .voice: "waveform"
        case .connections: "puzzlepiece.extension"
        case .channels: "bubble.left.and.bubble.right"
        case .meetings: "person.wave.2"
        case .secrets: "key"
        case .rules: "checkmark.shield"
        case .notifications: "bell.badge"
        case .appLock: "lock"
        case .thisMac: "desktopcomputer"
        case .phone: "iphone"
        case .appearance: "paintpalette"
        case .shortcuts: "keyboard"
        case .backup: "externaldrive.badge.timemachine"
        case .deleted: "trash"
        case .about: "info.circle"
        }
    }
}

/// What a page is for, and whether it counts only here.
struct SettingsPurpose: View {
    var section: SettingsSection

    var body: some View {
        if !section.purpose.isEmpty {
            Text(section.purpose + (section.isLocal ? " Only on this \(AuthKind.device)." : ""))
                .font(.acornCallout).foregroundStyle(AcornColor.inkSecondary).fixedSize(horizontal: false, vertical: true)
        }
    }
}

/// The row on a page that opens the page under it.
struct SettingsPageLink: View {
    var section: SettingsSection
    @Environment(AppModel.self) private var app

    var body: some View {
        Button { app.openSettings(.init(section)) } label: {
            SettingsRow(icon: section.symbol, iconTint: section.tint, title: section.title, subtitle: section.purpose) { RowChevron() }
        }
        .buttonStyle(.acornRow)
        .accessibilityIdentifier("settings.page.\(section.rawValue)")
    }
}

/// One settings section, shared by the Mac Settings window and iPhone.
public struct SettingsSectionView: View {
    public var section: SettingsSection
    public init(_ section: SettingsSection) { self.section = section }

    public var body: some View {
        switch section {
        case .server: ServerSettings()
        case .agents: AgentsAndKeysView()
        case .voice: FeatureSettings(feature: .voice) { VoiceSettingsView() }
        case .overview: OverviewView()
        case .access: AccessView()
        case .connections: ConnectionsPage()
        case .channels: FeatureSettings(feature: .channels) { ChannelsView() }
        case .meetings: FeatureSettings(feature: .meetings) { MeetingSettingsView() }
        case .secrets: SecretsView()
        case .rules: ApprovalSettingsView()
        case .notifications: NotificationSettings()
        case .appLock: AppLockSettingsView()
        case .thisMac: ThisMacSettings()
        case .phone:
            #if os(macOS)
            PhoneSettings()
            #else
            EmptyView()
            #endif
        case .appearance: AppearanceSettings()
        case .shortcuts:
            #if os(macOS)
            ShortcutsEditor(twoColumns: false)
            #else
            EmptyView()
            #endif
        case .backup: BackupSettingsView()
        case .deleted: DeletedView()
        case .about: AboutView()
        }
    }
}

/// iPhone: settings as a list of sections.
public struct SettingsList: View {
    @Environment(AppModel.self) private var app
    @State private var writesFeedback = false
    @State private var query = ""
    public init() {}
    private var isSearching: Bool { !query.trimmingCharacters(in: .whitespaces).isEmpty }

    public var body: some View {
        List {
            if let store = app.store, !isSearching {
                Section {
                    HStack(spacing: 12) {
                        AcornMark().frame(width: 40, height: 40)
                        VStack(alignment: .leading, spacing: 2) {
                            Text(store.serverInfo?.name ?? store.account.serverName).font(.acornHeadline)
                            Text(ServerAddress.display(store.account.serverURL))
                                .font(.acornCaption.monospaced()).foregroundStyle(AcornColor.inkSecondary)
                                .lineLimit(1).truncationMode(.middle)
                        }
                        Spacer()
                        ServerStatusBadge()
                    }
                    .padding(.vertical, 4)
                }
                .listRowBackground(AcornColor.surface)
            }
            if !isSearching {
                ForEach(SettingsCategory.allCases) { category in
                    Section(category.title ?? "") {
                        ForEach(category.sections) { s in
                            NavigationLink(value: s) {
                                HStack(spacing: 12) {
                                    IconTile(symbol: s.symbol, tint: s.tint)
                                    Text(s.title).font(.acornBody).foregroundStyle(AcornColor.ink)
                                    if s == .agents, let store = app.store {
                                        Spacer(minLength: 0)
                                        AgentUpdatesBadge().environment(store)
                                    }
                                }
                                .padding(.vertical, 2)
                            }
                            .accessibilityIdentifier("settings.page.\(s.rawValue)")
                        }
                    }
                }
                .listRowBackground(AcornColor.surface)
                Section {
                    Button { writesFeedback = true } label: {
                        HStack(spacing: 12) {
                            IconTile(symbol: AppAction.feedback.symbol, tint: AcornColor.accent)
                            Text("Send Feedback").font(.acornBody).foregroundStyle(AcornColor.ink)
                            Spacer(minLength: 0)
                        }
                        .padding(.vertical, 2).contentShape(Rectangle())
                    }
                    .buttonStyle(.plain)
                    .accessibilityIdentifier("settings.feedback")
                }
                .listRowBackground(AcornColor.surface)
            } else {
                results
            }
        }
        .scrollContentBackground(.hidden)
        .background(AcornColor.canvas)
        .navigationTitle("Settings")
        .sheet(isPresented: $writesFeedback) { FeedbackSheet() }
        #if os(iOS)
        .searchable(text: $query, prompt: "Search settings")
        #endif
        .navigationDestination(for: SettingsSection.self) { s in SettingsPhonePage(section: s) }
    }

    @ViewBuilder private var results: some View {
        let hits = SettingsCatalog.search(query)
        Section {
            if hits.isEmpty {
                Text("No setting found. Try another word.").font(.acornCallout).foregroundStyle(AcornColor.inkSecondary)
            }
            ForEach(hits) { hit in
                Button { app.open(setting: hit) } label: {
                    HStack(spacing: 12) {
                        IconTile(symbol: hit.symbol, tint: hit.tint)
                        VStack(alignment: .leading, spacing: 2) {
                            Text(hit.title).font(.acornBody).foregroundStyle(AcornColor.ink)
                            if hit.path != hit.title { Text(hit.path).font(.acornCaption).foregroundStyle(AcornColor.inkSecondary) }
                        }
                        Spacer(minLength: 0)
                        RowChevron()
                            .accessibilityHidden(true)
                    }
                    .padding(.vertical, 2)
                    .contentShape(Rectangle())
                }
                .buttonStyle(.plain)
            }
        }
        .listRowBackground(AcornColor.surface)
    }
}

/// iPhone: one page of Settings, with the row a search hit asked for.
private struct SettingsPhonePage: View {
    var section: SettingsSection
    @Environment(AppModel.self) private var app
    @State private var target: SettingsTarget?
    @State private var token = 0

    var body: some View {
        Group {
            #if os(iOS)
            if section == .appearance {
                PhoneAppearanceSettings(target: target, token: token)
            } else {
                scrolled
            }
            #else
            scrolled
            #endif
        }
        .background(AcornColor.canvas)
        .navigationTitle(section.title)
        .onAppear { take() }
        .onChange(of: app.settingsToken) { take() }
    }

    private var scrolled: some View {
        SettingsPageScroll(target: target, token: token) {
            VStack(alignment: .leading, spacing: 16) {
                SettingsPurpose(section: section).padding(.horizontal, Space.xs)
                SettingsSectionView(section)
            }
            .padding(16)
        }
    }

    private func take() {
        guard let t = app.settingsTarget, t.section == section else { return }
        app.settingsTarget = nil
        target = t
        token += 1
    }
}

// MARK: - Server & devices

struct ServerSettings: View {
    @Environment(AppModel.self) private var app
    @Environment(AcornStore.self) private var store
    @State private var code: PairingCode?
    @State private var error: AcornError?
    @State private var confirmSignOut = false
    @State private var forgetting: ServerAccount?
    @State private var removing: Device?

    var body: some View {
        VStack(alignment: .leading, spacing: 22) {
            if let disk = store.disk, disk.level != .ok { LowDiskCard(disk: disk) }
            SettingsGroup("Server") {
                SettingsRow(icon: "server.rack", title: store.serverInfo?.name ?? store.account.serverName, subtitle: ServerAddress.display(store.account.serverURL)) {
                    ServerStatusBadge()
                }
                if let info = store.serverInfo {
                    RowDivider(inset: 52)
                    SettingsRow(title: "Version", subtitle: AppUpdate.shared.newer(than: info.version).map { "Acorn \($0) is there. On the server, run: acorn update" }) { Text(info.version).font(.acornCallout).foregroundStyle(AcornColor.inkSecondary) }
                    // Not known while the server is away.
                    if !info.hostname.isEmpty {
                        RowDivider()
                        SettingsRow(title: "Host", subtitle: nil) { Text("\(info.hostname) · \(info.os)/\(info.arch)").font(.acornCallout).foregroundStyle(AcornColor.inkSecondary) }
                        RowDivider()
                        SettingsRow(title: "Up for", subtitle: nil) {
                            Text(Duration.seconds(info.uptimeSeconds).formatted(.units(allowed: [.days, .hours, .minutes], width: .abbreviated, maximumUnitCount: 2)))
                                .font(.acornCallout).foregroundStyle(AcornColor.inkSecondary)
                        }
                    }
                }
                if let disk = store.disk {
                    RowDivider()
                    Button { app.openSettings(.init(.backup, group: "Disk of the server")) } label: {
                        SettingsRow(title: "Disk", subtitle: nil) {
                            HStack(spacing: 6) {
                                Text("\(BackupSettingsView.size(disk.free)) free").font(.acornCallout)
                                    .foregroundStyle(disk.level == .ok ? AcornColor.inkSecondary : AcornColor.rust)
                                RowChevron()
                            }
                        }
                    }
                    .buttonStyle(.acornRow)
                    .accessibilityHint("Opens Backup & Storage")
                }
            }
            SettingsGroup("Pair another device", footer: "Enter the code in Acorn on the other device, or scan the QR code with your iPhone.") {
                if let code {
                    HStack(spacing: 18) {
                        if let qr = QRCode.image(for: DeepLink.pair(server: store.account.serverURL, code: code.code).url.absoluteString) {
                            qr.interpolation(.none).resizable().frame(width: 120, height: 120)
                                .padding(8).background(.white, in: RoundedRectangle(cornerRadius: Radius.m))
                        }
                        VStack(alignment: .leading, spacing: 6) {
                            Text(code.code.prefix(3) + " " + code.code.suffix(3))
                                .font(.system(size: 34, weight: .semibold, design: .monospaced)).textSelection(.enabled)
                            Text("Expires " + code.expiresAt.formatted(.relative(presentation: .named))).font(.acornCaption).foregroundStyle(AcornColor.inkSecondary)
                        }
                    }
                    .padding(14)
                } else {
                    Button { newCode() } label: { Label("Show Pairing Code", systemImage: "qrcode") }
                        .buttonStyle(.acornSecondary(small: true)).padding(12)
                }
            }
            #if os(macOS)
            SettingsGroup { SettingsPageLink(section: .phone) }
            #endif
            SettingsGroup("Devices") {
                ForEach(Array(store.devices.enumerated()), id: \.element.id) { idx, d in
                    if idx > 0 { RowDivider(inset: 52) }
                    SettingsRow(icon: d.platform == .ios ? "iphone" : d.platform == .macos ? "laptopcomputer" : "terminal",
                                iconTint: d.online ? AcornColor.moss : AcornColor.inkTertiary,
                                title: (d.name.isEmpty ? "Unnamed device" : d.name) + (d.id == store.deviceId ? " (this device)" : ""),
                                subtitle: d.online ? "Online" : "Last seen " + (d.lastSeenAt?.formatted(.relative(presentation: .named)) ?? "never")) {
                        if d.id != store.deviceId {
                            Button("Remove…") { removing = d }
                                .buttonStyle(.acornSecondary(small: true, tint: AcornColor.rust))
                        }
                    }
                }
            }
            if app.accounts.count > 1 {
                SettingsGroup("Other servers") {
                    ForEach(app.accounts.filter { $0.id != store.account.id }) { a in
                        SettingsRow(icon: "server.rack", title: a.serverName, subtitle: ServerAddress.display(a.serverURL)) {
                            HStack(spacing: 6) {
                                Button("Forget…", role: .destructive) { forgetting = a }
                                    .buttonStyle(.acornSecondary(small: true))
                                    .accessibilityLabel("Forget \(a.serverName)")
                                Button("Switch") { app.activate(a) }.buttonStyle(.acornSecondary(small: true))
                            }
                            .lineLimit(1).fixedSize()
                        }
                    }
                }
            }
            if let error { ErrorMessageView(error) }
            HStack {
                Button("Add Another Server…") {
                    app.onboarding = OnboardingModel()
                    app.onboarding.step = .connect
                    app.isOnboarding = true
                }
                .buttonStyle(.acornSecondary(small: true))
                .settingsMark("Add Another Server…")
                Spacer()
                Button("Sign Out…") { confirmSignOut = true }
                    .buttonStyle(.acornSecondary(small: true, tint: AcornColor.rust))
                    .settingsMark("Sign Out…")
            }
        }
        .task { await store.refreshDevices(); try? await store.refreshBackups() }
        .confirmationDialog("Sign out of \(store.account.serverName)?", isPresented: $confirmSignOut, titleVisibility: .visible) {
            Button("Sign Out", role: .destructive) { app.signOut(store.account) }
        } message: {
            Text("This device forgets the server. Your bots keep running.")
        }
        .confirmationDialog("Forget \(forgetting?.serverName ?? "this server")?", isPresented: Binding(get: { forgetting != nil }, set: { if !$0 { forgetting = nil } }), titleVisibility: .visible, presenting: forgetting) { a in
            Button("Forget", role: .destructive) { app.signOut(a) }
        } message: { _ in
            Text("This device stops connecting to it. Bots on that server keep running; you can add it again with a pairing code.")
        }
        .confirmationDialog("Remove \(removing?.name ?? "this device")?", isPresented: Binding(get: { removing != nil }, set: { if !$0 { removing = nil } }), titleVisibility: .visible, presenting: removing) { d in
            Button("Remove", role: .destructive) {
                Task { do { try await store.revokeDevice(d.id) } catch { self.error = AcornError.from(error) } }
            }
        } message: { _ in
            Text("It is signed out of this server at once and needs a new pairing code to come back.")
        }
    }

    func newCode() {
        Task { do { code = try await store.api.createPairingCode() } catch { self.error = AcornError.from(error) } }
    }
}

struct ServerStatusBadge: View {
    @Environment(AcornStore.self) private var store
    var body: some View {
        let connected = store.streamState == .connected
        Text(connected ? "Live" : "Offline")
            .font(.acornMicro)
            .foregroundStyle(connected ? AcornColor.moss : AcornColor.rust)
            .padding(.horizontal, 7).padding(.vertical, 2)
            .background((connected ? AcornColor.moss : AcornColor.rust).opacity(0.12), in: Capsule())
    }
}

// MARK: - This Mac

struct ThisMacSettings: View {
    @Environment(AcornStore.self) private var store
    @Environment(\.computerSettingsView) private var computerSettingsView

    var body: some View {
        VStack(alignment: .leading, spacing: 22) {
            computer
            AccessPicker(item: .ability(.computer), title: "Bots that may use a Mac")
        }
    }

    @ViewBuilder private var computer: some View {
        if let computerSettingsView {
            computerSettingsView(store)
        } else {
            VStack(alignment: .leading, spacing: 16) {
                SettingsGroup("Let bots use this Mac", footer: "When on, bots with the “Use your Mac” ability can see the screen, click, type and run commands here. Every action goes through approvals, with a Stop button on screen.") {
                    SettingsRow(icon: "desktopcomputer", title: "Computer control", subtitle: "Not included in this build of Acorn.") {
                        Toggle("Computer control", isOn: .constant(false)).labelsHidden().toggleStyle(.switch).disabled(true)
                    }
                }
            }
        }
    }
}

// MARK: - Appearance

public enum AppearanceMode: String, CaseIterable, Identifiable, Sendable {
    case system, light, dark
    public var id: String { rawValue }
    public var colorScheme: ColorScheme? { self == .light ? .light : self == .dark ? .dark : nil }
}

struct AppearanceSettings: View {
    @AppStorage("appearance") private var appearance: AppearanceMode = .system
    @AppStorage(AcornTheme.key) private var theme: AcornTheme = .acorn
    @AppStorage(ThreadWidth.key) private var threadWidth: ThreadWidth = .normal
    @AppStorage(ThreadDisplay.key) private var display = ThreadDisplay()
    @AppStorage(BusyDelivery.storageKey) private var busyEnter = BusyDelivery.queue.rawValue
    @AppStorage(SendKey.storageKey) private var sendKey: SendKey = .return
    @AppStorage(SuggestedMessage.key) private var suggests = true

    var body: some View {
        VStack(alignment: .leading, spacing: 22) {
            SettingsGroup("Theme") {
                HStack(alignment: .top, spacing: 12) {
                    ForEach(AcornTheme.allCases) { option in
                        Button { theme = option } label: {
                            VStack(alignment: .leading, spacing: 6) {
                                ThemeSwatch(theme: option, mode: appearance).frame(height: 84)
                                    .acornOutline(radius: Radius.m, stroke: theme == option ? AcornColor.accent : AcornColor.hairline, lineWidth: theme == option ? 2 : 1)
                                Text(option.title).font(.acornCallout.weight(.semibold)).foregroundStyle(AcornColor.ink)
                                Text(option.note).font(.acornCaption).foregroundStyle(AcornColor.inkSecondary)
                                    .fixedSize(horizontal: false, vertical: true)
                            }
                            .frame(maxWidth: .infinity, alignment: .leading)
                            .contentShape(Rectangle())
                        }
                        .buttonStyle(.plain)
                        .accessibilityIdentifier("settings.theme.\(option.rawValue)")
                        .accessibilityAddTraits(theme == option ? .isSelected : [])
                    }
                }
                .padding(14)
                RowDivider()
                SettingsRow(title: "Light or dark", subtitle: "System follows your device.") {
                    SegmentedChoice("Light or dark", selection: $appearance, options: AppearanceMode.allCases) { $0.rawValue.capitalized }.fixedSize()
                    .accessibilityIdentifier("settings.appearance")
                }
            }
            #if os(macOS)
            SettingsGroup("Text") { TextSizeRow() }
            #endif
            SettingsGroup("Thread") {
                SettingsRow(title: "Width", subtitle: "How wide the text of a chat may become in a large window.") {
                    SegmentedChoice("Width", selection: $threadWidth, options: ThreadWidth.allCases) { $0.title }.fixedSize()
                    .accessibilityIdentifier("settings.thread.width")
                }
                RowDivider()
                SettingsRow(title: "Link previews", subtitle: LinkPreviewSwitch.note) { LinkPreviewSwitch() }
                RowDivider()
                SettingsRow(title: "Tool calls", subtitle: toolCallsNote) {
                    SegmentedChoice("Tool calls", selection: $display.toolCalls, options: ThreadDisplay.ToolCalls.allCases) { $0.title }.fixedSize()
                    .accessibilityIdentifier("settings.thread.toolCalls")
                }
                RowDivider()
                SettingsRow(title: "Thinking", subtitle: "The bot's reasoning before it answers, folded to one line.") {
                    Toggle("Thinking", isOn: $display.showsThinking).labelsHidden().toggleStyle(.switch).tint(AcornColor.moss)
                }
                RowDivider()
                VStack(alignment: .leading, spacing: 10) {
                    Text("Line after each answer").font(.acornBody).foregroundStyle(AcornColor.ink)
                    HStack(spacing: 6) {
                        summaryChip("Time", $display.summaryTime)
                        summaryChip("Tool count", $display.summaryTools)
                        summaryChip("Model", $display.summaryModel)
                        summaryChip("Tokens", $display.summaryTokens)
                    }
                    let sample = TurnSummaryView.parts(Self.sampleTurn, display: display) { _ in "Sonnet 5.5" }
                    HStack(spacing: 6) {
                        if sample.isEmpty {
                            Text("No line is shown.")
                        } else {
                            Image(systemName: "checkmark").font(.system(size: 8, weight: .heavy))
                            Text(sample.joined(separator: " · "))
                        }
                    }
                    .font(.acornMicro).foregroundStyle(AcornColor.inkTertiary)
                    .accessibilityIdentifier("settings.thread.summarySample")
                }
                .padding(.horizontal, 14).padding(.vertical, 12)
                .frame(maxWidth: .infinity, alignment: .leading)
                .settingsMark("Line after each answer")
            }
            SettingsGroup("Message field") {
                SettingsRow(title: "Send with", subtitle: sendKey.note) {
                    SegmentedChoice("Send with", selection: $sendKey, options: SendKey.allCases) { $0.title }.fixedSize()
                        .accessibilityIdentifier("settings.sendKey")
                }
                RowDivider()
                SettingsRow(title: "While a bot works, Send…", subtitle: busyEnterNote) {
                    SegmentedChoice("While a bot works, Send", selection: $busyEnter, options: BusyDelivery.allCases.map(\.rawValue)) { BusyDelivery(rawValue: $0)?.title ?? "" }.fixedSize()
                    .accessibilityIdentifier("settings.busyEnter")
                }
                RowDivider()
                SettingsRow(title: "Suggest the next message", subtitle: "After an answer, in gray in the empty field. ⇥ takes it. Uses a small, cheap model.") {
                    Toggle("Suggest the next message", isOn: $suggests).labelsHidden().toggleStyle(.switch).tint(AcornColor.moss)
                        .accessibilityIdentifier("settings.suggest")
                }
            }
        }
    }
}

extension AppearanceSettings {
    var busyEnterNote: String {
        BusyDelivery.note(BusyDelivery(rawValue: busyEnter) ?? .queue) + " \(sendKey.alternateKeys) does the other. Only on this Mac."
    }

    static let sampleTurn = TurnSummaryData(durationMs: 13_000, toolCalls: 3, brain: .acp("claude-acp"), usage: TokenUsage(inputTokens: 500, outputTokens: 155))

    var toolCallsNote: String {
        switch display.toolCalls {
        case .steps: return "A card with a row for each step."
        case .line: return "One line, such as “Used 3 tools”. Click it to see the steps."
        case .hidden: return "Not shown. Approvals and errors still appear."
        }
    }

    func summaryChip(_ title: String, _ isOn: Binding<Bool>) -> some View {
        Button { isOn.wrappedValue.toggle() } label: { Chip(title, icon: isOn.wrappedValue ? "checkmark" : nil, isOn: isOn.wrappedValue).fixedSize() }
            .buttonStyle(.plain)
            .accessibilityAddTraits(isOn.wrappedValue ? .isSelected : [])
    }
}

/// A small sketch of a window in a theme: page, card, text and accent.
struct ThemeSwatch: View {
    var theme: AcornTheme
    var mode: AppearanceMode
    @Environment(\.colorScheme) private var scheme

    var body: some View {
        HStack(spacing: 0) {
            switch mode {
            case .system:
                half(dark: false)
                half(dark: true)
            case .light: half(dark: false)
            case .dark: half(dark: true)
            }
        }
        .clipShape(RoundedRectangle(cornerRadius: Radius.m, style: .continuous))
        .accessibilityHidden(true)
    }

    /// Flexible in width: three cards side by side fit a 720 point window
    /// also when each shows a light and a dark half.
    private func half(dark: Bool) -> some View {
        let p = theme.sample(dark: dark)
        return VStack(alignment: .leading, spacing: 7) {
            RoundedRectangle(cornerRadius: 2.5).fill(p.ink).frame(maxWidth: 38).frame(height: 5)
            RoundedRectangle(cornerRadius: Radius.s, style: .continuous).fill(p.card)
                .overlay(RoundedRectangle(cornerRadius: Radius.s, style: .continuous).strokeBorder(p.ink.opacity(0.12), lineWidth: 1))
                .overlay(alignment: .leading) {
                    VStack(alignment: .leading, spacing: 4) {
                        Capsule().fill(p.ink.opacity(0.45)).frame(maxWidth: 46).frame(height: 3.5)
                        Capsule().fill(p.ink.opacity(0.25)).frame(maxWidth: 30).frame(height: 3.5)
                    }
                    .padding(.horizontal, 8)
                }
                .frame(maxWidth: 84).frame(height: textScaled(30))
            Capsule().fill(p.accent).frame(maxWidth: 34).frame(height: 10)
        }
        .padding(11)
        .frame(minWidth: 0, maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
        .background(LinearGradient(colors: p.page, startPoint: .topLeading, endPoint: .bottomTrailing))
        .clipped()
    }
}

// MARK: - About

struct AboutView: View {
    var body: some View {
        VStack(spacing: 12) {
            AcornAppIcon(style: .macOS).frame(width: 110, height: 110)
            Text("Acorn").font(.acornDisplay(28))
            Text("Version \(Bundle.main.infoDictionary?["CFBundleShortVersionString"] as? String ?? "0.1") (\(Bundle.main.infoDictionary?["CFBundleVersion"] as? String ?? "1"))")
                .font(.acornCaption).foregroundStyle(AcornColor.inkSecondary)
            Text("A self-hosted home for persistent AI bots.\nYour server, your bots, any brain.")
                .font(.acornBody).foregroundStyle(AcornColor.inkSecondary).multilineTextAlignment(.center)
            Text("Free software under the AGPL. [Source code](\(AcornRelease.source.absoluteString)) · [Licenses](\(AcornRelease.source.appendingPathComponent("blob/main/THIRD-PARTY.txt").absoluteString))")
                .font(.acornCaption).foregroundStyle(AcornColor.inkSecondary).tint(AcornColor.accent).multilineTextAlignment(.center)
            HelpAcornGroup().padding(.top, Space.l)
            #if os(macOS)
            AppUpdateGroup().padding(.top, Space.s)
            #endif
        }
        .frame(maxWidth: .infinity)
        .padding(.vertical, 24)
    }
}

#if os(macOS)
struct AppUpdateGroup: View {
    var update = AppUpdate.shared
    @AppStorage(AppUpdate.settingKey) private var looks = true

    var body: some View {
        VStack(alignment: .leading, spacing: Space.m) {
            SettingsGroup("New versions") {
                let new = update.newer(than: AppUpdate.own)
                SettingsRow(icon: "arrow.down.circle", title: new.map { "Acorn \($0) is there" } ?? "Update",
                            subtitle: new == nil ? (update.latest == nil ? nil : "This is the newest version.") : "Acorn starts again by itself.") {
                    if new != nil {
                        Button(update.isInstalling ? "Installing…" : "Update Now") { Task { await update.install() } }
                            .buttonStyle(.acornSecondary(small: true)).disabled(update.isInstalling)
                    } else {
                        Button(update.isLooking ? "Looking…" : "Look Now") { Task { await update.look() } }
                            .buttonStyle(.acornSecondary(small: true)).disabled(update.isLooking)
                    }
                }
                RowDivider(inset: 52)
                SettingsRow(icon: "clock", title: "Look every day", subtitle: "Asks the download page for its version number, and sends nothing about you.") {
                    Toggle("Look every day", isOn: $looks).labelsHidden().toggleStyle(.switch).tint(AcornColor.moss)
                }
            }
            if let error = update.error { ErrorMessageView(error) }
        }
        .multilineTextAlignment(.leading)
    }
}
#endif

// MARK: - QR


enum QRCode {
    static func image(for string: String) -> Image? {
        let filter = CIFilter.qrCodeGenerator()
        filter.message = Data(string.utf8)
        filter.correctionLevel = "M"
        guard let output = filter.outputImage?.transformed(by: CGAffineTransform(scaleX: 8, y: 8)) else { return nil }
        let context = CIContext()
        guard let cg = context.createCGImage(output, from: output.extent) else { return nil }
        return Image(decorative: cg, scale: 1)
    }
}
