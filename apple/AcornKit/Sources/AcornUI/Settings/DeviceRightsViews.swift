import SwiftUI

// What a device may do: chosen when it is paired, changed in the list of
// devices, and said where a limited device leaves something out.

/// Settings › Devices.
struct DeviceSettingsView: View {
    @Environment(AcornStore.self) private var store

    var body: some View {
        VStack(alignment: .leading, spacing: 22) {
            ThisDeviceRightsGroup()
            DevicesGroup()
            if store.maySetUp {
                PairDeviceGroup()
                #if os(macOS)
                SettingsGroup { SettingsPageLink(section: .phone) }
                #endif
                IdleDevicesGroup()
            }
        }
        .task { await store.refreshDevices() }
    }
}

// MARK: - Pairing

/// A code for another device, and what that device may do. A code works once
/// and for ten minutes; it leaves the page when it ends.
struct PairDeviceGroup: View {
    @Environment(AcornStore.self) private var store
    @State private var rights = DeviceRights.all
    @State private var code: PairingCode?
    @State private var busy = false
    @State private var error: AcornError?

    var body: some View {
        SettingsGroup(String(localized: "Add a device"), footer: code == nil ? nil : String(localized: "Scan the QR code with your iPhone, or enter the code in Acorn on the other device.")) {
            SettingsRow(title: String(localized: "Access"), subtitle: rights.summary) {
                PopUpPicker(String(localized: "Access"), selection: Binding(get: { rights }, set: { rights = $0; code = nil })) {
                    ForEach(DeviceRights.allCases) { Text($0.title).tag($0) }
                }
                .labelsHidden().fixedSize()
                .accessibilityLabel("New device access")
                .accessibilityIdentifier("settings.pair.rights")
            }
            RowDivider(inset: 12)
            if let code {
                HStack(spacing: 18) {
                    if let qr = QRCode.image(for: DeepLink.pair(server: store.account.serverURL, code: code.code).url.absoluteString) {
                        qr.interpolation(.none).resizable().frame(width: 120, height: 120)
                            .padding(8).background(.white, in: RoundedRectangle(cornerRadius: Radius.m))
                    }
                    VStack(alignment: .leading, spacing: 6) {
                        Text(code.code.prefix(3) + " " + code.code.suffix(3))
                            .font(.system(size: 34, weight: .semibold, design: .monospaced)).textSelection(.enabled)
                        Text("Single-use. Expires at \(code.expiresAt.formatted(date: .omitted, time: .shortened)).")
                            .font(.acornCaption).foregroundStyle(AcornColor.inkSecondary)
                            .fixedSize(horizontal: false, vertical: true)
                        Button("New Code") { show() }.buttonStyle(.acornSecondary(small: true)).disabled(busy)
                    }
                }
                .groupRow(vertical: 14)
            } else {
                Button { show() } label: { Label("Show Pairing Code", systemImage: "qrcode") }
                    .buttonStyle(.acornSecondary(small: true)).disabled(busy).groupRow(vertical: 12)
            }
            if let error { ErrorMessageView(error).groupRow(vertical: 12) }
        }
        .task(id: code) {
            guard let code else { return }
            try? await Task.sleep(for: .seconds(code.expiresAt.timeIntervalSinceNow))
            if !Task.isCancelled { self.code = nil }
        }
    }

    private func show() {
        busy = true
        error = nil
        let asked = rights
        Task {
            do {
                let new = try await store.api.createPairingCode(rights: asked)
                // Another choice meanwhile: this code would give too much or too little.
                if asked == rights { code = new }
            } catch { self.error = AcornError.from(error) }
            busy = false
        }
    }
}

// MARK: - The devices

/// This device, then the ones in use. Old ones do not fill the page.
struct DeviceOrder {
    var recent: [Device], older: [Device]
    static let days = 7, most = 5

    init(_ devices: [Device], own: String?, now: Date = .now) {
        func rank(_ d: Device) -> Int { d.id == own ? 0 : d.online ? 1 : 2 }
        let sorted = devices.sorted { (rank($0), $1.lastSeenAt ?? .distantPast) < (rank($1), $0.lastSeenAt ?? .distantPast) }
        let end = now.addingTimeInterval(-Double(Self.days) * 86_400)
        recent = Array(sorted.prefix { rank($0) < 2 || ($0.lastSeenAt ?? .distantPast) > end }.prefix(Self.most))
        older = Array(sorted.dropFirst(recent.count))
        // A row that says "1 more" takes the place of the one.
        if older.count == 1 { recent += older; older = [] }
    }
}

struct DevicesGroup: View {
    @Environment(AcornStore.self) private var store
    @State private var removing: Device?
    /// This device is about to take rights from itself.
    @State private var lowering: Lowering?
    @State private var error: AcornError?

    @State private var showsAll = false

    private struct Lowering { var device: Device; var rights: DeviceRights }

    var body: some View {
        let list = DeviceOrder(store.devices, own: store.deviceId)
        SettingsGroup {
            ForEach(Array((showsAll ? list.recent + list.older : list.recent).enumerated()), id: \.element.id) { idx, d in
                if idx > 0 { RowDivider(inset: 52) }
                SettingsRow(icon: d.platform == .ios ? "iphone" : d.platform == .macos ? "laptopcomputer" : "terminal",
                            iconTint: d.online ? AcornColor.moss : AcornColor.inkTertiary,
                            title: name(d), subtitle: facts(d)) {
                    if store.maySetUp {
                        menu(d)
                            .modifier(AsksToRemove(device: d, removing: $removing, name: name(d)) { run { try await store.revokeDevice(d.id) } })
                    }
                }
            }
            if !list.older.isEmpty {
                RowDivider(inset: 52)
                FoldRow(title: showsAll ? String(localized: "Show Fewer") : String(localized: "Show \(list.older.count) More"), inset: 52) { Motion.toggle(opening: !showsAll) { showsAll.toggle() } }
            }
            if let error { ErrorMessageView(error).groupRow(vertical: 12) }
        }
        .alert("Limit this device?", isPresented: Binding(get: { lowering != nil }, set: { if !$0 { lowering = nil } }), presenting: lowering) { l in
            Button("Limit to “\(l.rights.title)”", role: .destructive) { run { try await store.setRights(l.rights, of: l.device) } }
            Button("Cancel", role: .cancel) {}
        } message: { _ in
            Text("You can’t undo this here. Only another device with full access can.")
        }
    }

    /// On the button that asks: there the iPhone shows the question.
    private struct AsksToRemove: ViewModifier {
        var device: Device
        @Binding var removing: Device?
        var name: String
        var remove: () -> Void

        func body(content: Content) -> some View {
            content.confirmationDialog("Remove \(name)?", isPresented: $removing.holds(device), titleVisibility: .visible) {
                Button("Remove", role: .destructive, action: remove)
            } message: {
                Text("Signs out immediately. Reconnecting requires a new pairing code.")
            }
        }
    }

    private func menu(_ d: Device) -> some View {
        Menu {
            Picker("Access", selection: Binding(get: { d.rights ?? .all }, set: { set($0, d) })) {
                ForEach(DeviceRights.allCases) { Text($0.title).tag($0) }
            }
            .pickerStyle(.inline)
            if !isThis(d) {
                Divider()
                Button("Remove…", role: .destructive) { removing = d }
            }
        } label: { Image(systemName: "ellipsis") }
            .menuIndicator(.hidden).menuStyle(.button).buttonStyle(.acornIcon(size: 26)).fixedSize().fingerMenu()
            .accessibilityLabel("Access for \(name(d))")
            .accessibilityIdentifier("settings.device.\(d.id)")
    }

    private func isThis(_ d: Device) -> Bool { d.id == store.deviceId }
    private func name(_ d: Device) -> String { d.name.isEmpty ? String(localized: "Unnamed device") : d.name }

    private func facts(_ d: Device) -> String {
        let seen = isThis(d) ? String(localized: "This device") : d.online ? String(localized: "Online") : d.lastSeenAt.map { String(localized: "Last seen \($0.formatted(.relative(presentation: .named)))") } ?? String(localized: "Never seen")
        return [d.rights?.title, seen].compactMap { $0 }.joined(separator: " · ")
    }

    private func set(_ rights: DeviceRights, _ d: Device) {
        guard rights != d.rights else { return }
        if isThis(d), rights != .all { lowering = Lowering(device: d, rights: rights) } else { run { try await store.setRights(rights, of: d) } }
    }

    private func run(_ work: @escaping () async throws -> Void) {
        error = nil
        Task { do { try await work() } catch { self.error = AcornError.from(error); Haptics.error() } }
    }
}

/// Off by default: signs out devices nobody used for a long time.
struct IdleDevicesGroup: View {
    @Environment(AcornStore.self) private var store
    @State private var days: Int?
    /// The choice that signs devices out at once, until the user agrees.
    @State private var asked = 0
    @State private var asks = false
    @State private var error: AcornError?

    var body: some View {
        if store.maySetUp {
            SettingsGroup {
                SettingsRow(title: String(localized: "Sign out unused devices")) {
                    if let days {
                        PopUpPicker(String(localized: "Sign out unused devices"), selection: Binding(get: { days }, set: { choose($0) })) {
                            ForEach(DeviceSettings.choices, id: \.self) { Text(Self.title($0)).tag($0) }
                        }
                        .labelsHidden().fixedSize()
                        .accessibilityLabel("Sign out unused devices")
                        .accessibilityIdentifier("settings.devices.idle")
                        .confirmationDialog("Sign out devices now?", isPresented: $asks, titleVisibility: .visible) {
                            Button("Sign Out", role: .destructive) { save(asked) }
                        } message: {
                            Text("Inactive for \(asked) days: \(idle(asked).map { $0.name.isEmpty ? String(localized: "Unnamed device") : $0.name }.formatted()).")
                        }
                    } else if error == nil {
                        ProgressView().controlSize(.small)
                    }
                }
                if let error { ErrorMessageView(error) { Task { await load() } }.groupRow(vertical: 12) }
            }
            .task { await load() }
        }
    }

    static func title(_ days: Int) -> String { days == 0 ? String(localized: "Never") : String(localized: "After \(days) days") }

    private func idle(_ days: Int) -> [Device] { store.devices.filter { $0.id != store.deviceId && $0.isIdle(days: days) } }

    private func choose(_ n: Int) {
        guard n != days else { return }
        if idle(n).isEmpty { save(n) } else { asked = n; asks = true }
    }

    private func load() async {
        error = nil
        do { days = try await store.api.deviceSettings().signOutAfterDays } catch { self.error = AcornError.from(error) }
    }

    private func save(_ n: Int) {
        let before = days
        days = n
        error = nil
        Task {
            do {
                days = try await store.api.setDeviceSettings(DeviceSettings(signOutAfterDays: n)).signOutAfterDays
                await store.refreshDevices()
            } catch {
                days = before
                self.error = AcornError.from(error)
            }
        }
    }
}

// MARK: - On a limited device

/// Settings › Devices on a limited device: what it may do, and where
/// that is changed.
struct ThisDeviceRightsGroup: View {
    @Environment(AcornStore.self) private var store

    var body: some View {
        if let rights = store.deviceRights, rights != .all {
            SettingsGroup(footer: LimitedDevice.remedy) {
                SettingsRow(icon: "lock.shield.fill", iconTint: AcornColor.sky, title: rights.title, subtitle: rights.summary)
            }
        }
    }
}

enum LimitedDevice {
    static let remedy = String(localized: "Change this in Settings › Devices on a device with full access.")

    /// Why a card has no buttons here.
    static func why(_ request: ApprovalRequest) -> String {
        request.isSecretRequest ? String(localized: "This device can’t enter secrets. Respond on a full-access device.")
            : request.lasts ? String(localized: "Permanent approvals require a full-access device.")
            : String(localized: "This device is chat-only. Respond on another device.")
    }
}

/// The one line where a limited device leaves something out.
struct LimitedLine: View {
    var text: String
    init(_ text: String) { self.text = text }

    var body: some View {
        Label(text, systemImage: "lock.shield")
            .font(.acornCaption).foregroundStyle(AcornColor.inkSecondary)
            .fixedSize(horizontal: false, vertical: true)
            .accessibilityElement(children: .combine)
    }
}

/// In place of a sheet that changes something: a link, a title or a key can
/// still ask for it.
private struct NeedsEverything: ViewModifier {
    var title: String
    @Environment(AcornStore.self) private var store
    @Environment(\.dismiss) private var dismiss

    func body(content: Content) -> some View {
        if store.maySetUp { content } else {
            SheetScaffold(title, size: CGSize(width: 460, height: 320), cancelTitle: nil, confirm: SheetConfirm(String(localized: "Done")) { dismiss() }) {
                EmptyStateView(symbol: "lock.shield", title: String(localized: "Not on this device"), message: String(localized: "Chat-only device. Can’t change bots or settings.") + " " + LimitedDevice.remedy)
            }
        }
    }
}

extension View {
    /// The content of a sheet that only a device with every right can use.
    func needsEverything(_ title: String) -> some View { modifier(NeedsEverything(title: title)) }
}

// MARK: - What is there

extension AcornStore {
    /// The button of a section, on a device that may use it.
    func setUp(_ title: String, _ run: @escaping () -> Void) -> (String, () -> Void)? { maySetUp ? (title, run) : nil }

    func shows(_ page: SettingsSection) -> Bool {
        if maySetUp { return true }
        switch page {
        // Of this device, and where its rights stand.
        case .general, .appearance, .notifications, .shortcuts, .appLock, .server, .addresses, .devices, .about: return true
        // Only what this device asks its owner.
        case .rules: return mayApprove
        default: return false
        }
    }
}

extension AppModel {
    /// The groups that this device has pages of: no title stands over nothing.
    var settingsCategories: [SettingsCategory] { SettingsCategory.allCases.filter { !pages($0).isEmpty } }

    func pages(_ category: SettingsCategory) -> [SettingsSection] { category.sections.filter { store?.shows($0) ?? true } }

    func searchSettings(_ query: String, limit: Int = 30) -> [SettingsEntry] {
        guard let store, !store.maySetUp else { return SettingsCatalog.search(query, in: SettingsCatalog.all + (store?.ownSettings ?? []), limit: limit) }
        let own = SettingsCatalog.all.filter { e in
            switch e.place {
            case .settings(let t): store.shows(t.section) && !e.needsEverything
            case .bot: false
            }
        }
        return SettingsCatalog.search(query, in: own, limit: limit)
    }
}

extension AppAction {
    /// Changes bots or settings, or shows what only a full device may see.
    var needsEverything: Bool {
        switch self {
        case .files, .usage, .connections, .secrets, .addMail, .newBot, .newGroup, .duplicateBot, .shareBot, .importBot, .renameChat, .brain, .moreEffort, .lessEffort,
             .botSettings, .memory, .openWork: true
        default: false
        }
    }
}

extension AcornCommand {
    var needsEverything: Bool { [.model, .effort, .memory, .files, .settings, .new, .routine].contains(self) }
}
