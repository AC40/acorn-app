import SwiftUI
import UniformTypeIdentifiers
#if os(macOS)
import AppKit
#endif

/// A backup file on its way to or from the server. It goes on when the page
/// is closed.
@MainActor
@Observable
final class BackupTransfer {
    static let shared = BackupTransfer()

    enum Direction { case down, up }
    private(set) var direction: Direction?
    private(set) var progress: Double = 0
    private(set) var error: AcornError?
    /// What the last transfer did, in words.
    private(set) var done: String?
    @ObservationIgnored private var task: Task<Void, Never>?

    var isRunning: Bool { direction != nil }

    func cancel() { task?.cancel() }
    func clear() { error = nil; done = nil }
    func fail(_ e: AcornError) { error = e }

    private func run(_ d: Direction, _ work: @escaping () async throws -> String?) {
        guard direction == nil else { return }
        direction = d
        progress = 0
        clear()
        task = Task {
            do { done = try await work() } catch {
                let e = AcornError.from(error)
                if e.code != "cancelled" { self.error = e }
            }
            direction = nil
        }
    }

    /// Mac: `target` is where the user wants the file. iPhone: the share
    /// sheet opens when the file is here.
    func download(_ backup: Backup, password: String, target: URL?, api: APIClient) {
        run(.down) {
            // Without a password the file holds every secret in readable form:
            // it goes away as soon as it is saved or shared. What a crash
            // leaves behind goes with the previews at the next start.
            let folder = FilePreviewLoader.tempURL(name: String(localized: "Backup"))
            let file = try await api.downloadBackup(backup, password: password, to: folder) { self.progress = $0 }
            #if os(macOS)
            defer { try? FileManager.default.removeItem(at: folder) }
            guard let target else { return nil }
            try await FileExport.put(file, at: target)
            return String(localized: "Saved as \(target.lastPathComponent).")
            #else
            FileExport.share([file]) { try? FileManager.default.removeItem(at: folder) }
            return nil
            #endif
        }
    }

    func upload(_ file: URL, store: AcornStore) {
        run(.up) {
            let scoped = file.startAccessingSecurityScopedResource()
            defer { if scoped { file.stopAccessingSecurityScopedResource() } }
            let b = try await store.api.uploadBackup(file) { self.progress = $0 }
            try? await store.refreshBackups()
            return b.locked ? String(localized: "Uploaded. Unlock it with its password to restore.") : String(localized: "Uploaded. Choose Restore from its menu to apply it.")
        }
    }
}

/// Settings › Backups.
struct BackupSettingsView: View {
    @Environment(AcornStore.self) private var store
    @State private var error: AcornError?
    @State private var showsAll = false
    @State private var downloading: Backup?
    @State private var restoring: Backup?
    @State private var unlocking: Backup?
    @State private var deleting: Backup?
    @State private var choosesFile = false
    private let transfer = BackupTransfer.shared

    static let fileType = UTType(filenameExtension: "acornbackup") ?? .data

    var body: some View {
        VStack(alignment: .leading, spacing: 22) {
            if let o = store.backups {
                if let d = o.disk, d.level != .ok { LowDiskCard(disk: d) }
                now(o)
                schedule(o)
                list(o)
                if let place = o.offsite { OffsiteGroup(status: place, overview: o) }
                fromFile
            } else if let error {
                ErrorMessageView(error) { Task { await load() } }
            } else {
                SkeletonRows(count: 4, avatar: false)
            }
        }
        .animation(Motion.standard, value: store.backups?.job == nil)
        // Again when the connection is back. While it is away, what the page has stays.
        .task(id: store.streamState == .connected) {
            if store.backups == nil || store.streamState == .connected { await load() }
        }
        .onDisappear { if !transfer.isRunning { transfer.clear() } }
        .sheet(item: $downloading) { BackupDownloadSheet(backup: $0) }
        .sheet(item: $restoring) { b in BackupRestoreSheet(backup: b) { run { try await store.api.restoreBackup(b.id) } } }
        .sheet(item: $unlocking) { BackupUnlockSheet(backup: $0) }
        .fileImporter(isPresented: $choosesFile, allowedContentTypes: [Self.fileType, .data]) { result in
            if case .success(let url) = result { transfer.upload(url, store: store) }
        }
        .accessibilityIdentifier("settings.backup.page")
    }

    private func load() async {
        do { try await store.refreshBackups(); error = nil } catch {
            let e = AcornError.from(error)
            // Another load has begun.
            guard e.code != "cancelled" else { return }
            self.error = e
        }
    }

    private func run(_ work: @escaping () async throws -> BackupOverview) {
        error = nil
        Task {
            do { store.setBackups(try await work()) } catch { self.error = AcornError.from(error) }
        }
    }

    // MARK: Now

    private func now(_ o: BackupOverview) -> some View {
        SettingsGroup {
            if let job = o.job {
                BackupJobRow(job: job) { run { try await store.api.cancelBackup(); return try await store.api.backups() } }
            } else {
                SettingsRow(title: newest(o).map { String(localized: "Last backup \(Self.ago($0.createdAt))") } ?? String(localized: "No backup yet"),
                            subtitle: String(localized: "Includes bots, chats, memory, files, settings, and secrets.")) {
                    Button("Back Up Now") { run { try await store.api.startBackup() } }
                        .buttonStyle(.acornSecondary(small: true)).keepsOneLine()
                        .accessibilityIdentifier("backup.now")
                }
            }
            if o.job == nil, let last = o.last, !last.ok {
                RowDivider()
                outcome(last, title: last.kind == .restore ? String(localized: "Last restore failed") : String(localized: "Last backup failed"))
            }
            if o.job == nil, let r = o.lastRestore, r.ok, r.at > .now.addingTimeInterval(-86_400) {
                RowDivider()
                outcome(r, title: String(localized: "Restored \(Self.ago(r.at))"))
            }
            if let error, store.backups != nil { RowDivider(); ErrorMessageView(error).padding(Space.m) }
        }
    }

    private func newest(_ o: BackupOverview) -> Backup? { o.backups.filter { $0.kind != .uploaded }.max { $0.createdAt < $1.createdAt } }

    private func outcome(_ r: BackupOutcome, title: String) -> some View {
        HStack(alignment: .top, spacing: Space.m) {
            Image(systemName: r.ok ? "checkmark.circle.fill" : "exclamationmark.triangle.fill").font(.system(size: 13, weight: .semibold))
                .foregroundStyle(r.ok ? AcornColor.moss : AcornColor.rust).frame(width: textScaled(28))
            VStack(alignment: .leading, spacing: 2) {
                Text(title).font(.acornBody).foregroundStyle(AcornColor.ink)
                if !r.message.isEmpty { Text(r.message).font(.acornCaption).foregroundStyle(AcornColor.inkSecondary) }
                if let s = r.skipped, !s.isEmpty {
                    Text(s.count > 3 ? "Skipped: \(s.prefix(3).joined(separator: ", ")) and \(s.count - 3) more" : "Skipped: \(s.joined(separator: ", "))").font(.acornCaption).foregroundStyle(AcornColor.inkSecondary)
                }
            }
            .fixedSize(horizontal: false, vertical: true)
            Spacer(minLength: 0)
        }
        .groupRow(vertical: Space.s + 2)
        .accessibilityElement(children: .combine)
    }

    // MARK: Schedule

    private func schedule(_ o: BackupOverview) -> some View {
        let s = o.settings
        func set(_ change: (inout BackupSettings) -> Void) {
            var next = s
            change(&next)
            guard next != s else { return }
            run { try await store.api.saveBackupSettings(next) }
        }
        return SettingsGroup(String(localized: "Automatic backups")) {
            SettingsRow(title: String(localized: "Schedule"), subtitle: next(o)) {
                PopUpPicker(String(localized: "Schedule"), selection: Binding(get: { s.every }, set: { v in set { $0.every = v } })) {
                    ForEach(BackupSettings.Every.allCases, id: \.self) { Text(Self.name($0)).tag($0) }
                }
                .accessibilityIdentifier("backup.every")
            }
            if s.every != .off {
                if s.every == .weekly {
                    RowDivider()
                    SettingsRow(title: String(localized: "Day")) {
                        PopUpPicker(String(localized: "Day"), selection: Binding(get: { s.weekday }, set: { v in set { $0.weekday = v } })) {
                            ForEach(0..<7, id: \.self) { Text(Calendar.current.weekdaySymbols[$0]).tag($0) }
                        }
                    }
                }
                RowDivider()
                SettingsRow(title: String(localized: "Time (clock)", defaultValue: "Time")) {
                    PopUpPicker(String(localized: "Time (clock)", defaultValue: "Time"), selection: Binding(get: { s.time }, set: { v in set { $0.time = v } })) {
                        ForEach(Self.times(with: s.time), id: \.self) { Text(Self.clock($0)).tag($0) }
                    }
                }
                RowDivider()
                SettingsRow(title: String(localized: "Keep"), subtitle: String(localized: "Manual backups aren’t deleted automatically.")) {
                    PopUpPicker(String(localized: "Keep"), selection: Binding(get: { s.keep }, set: { v in set { $0.keep = v } })) {
                        ForEach(Set([1, 3, 5, 7, 14, 30, 60, s.keep]).sorted(), id: \.self) { Text(Self.count($0)).tag($0) }
                    }
                    .accessibilityIdentifier("backup.keep")
                }
            }
            // Without a schedule it matters only when it stops a backup.
            if s.every != .off || o.used > s.maxBytes / 2 {
                RowDivider()
                SettingsRow(title: String(localized: "Storage limit"), subtitle: String(localized: "\(Self.size(o.used)) used by all backups")) {
                    PopUpPicker(String(localized: "Storage limit"), selection: Binding(get: { s.maxBytes }, set: { v in set { $0.maxBytes = v } })) {
                        ForEach(Set([1, 2, 5, 10, 20, 50, 100].map { Int64($0) << 30 } + [s.maxBytes]).sorted(), id: \.self) { Text(Self.limit($0)).tag($0) }
                    }
                }
            }
        }
    }

    private func next(_ o: BackupOverview) -> String? {
        guard o.settings.every != .off, let at = o.nextAt else { return nil }
        return String(localized: "Next: \(at.formatted(.dateTime.weekday(.wide).day().month(.wide).hour().minute()))")
    }

    // MARK: List

    @ViewBuilder private func list(_ o: BackupOverview) -> some View {
        // Four with the row that shows the rest is no shorter than four.
        let folds = o.backups.count > 4, inset = 24 + textScaled(28)
        if !o.backups.isEmpty || transfer.direction == .down || transfer.done != nil {
            SettingsGroup(String(localized: "Backups")) {
            ForEach(Array(o.backups.prefix(folds && !showsAll ? 3 : o.backups.count).enumerated()), id: \.element.id) { i, b in
                if i > 0 { RowDivider(inset: inset) }
                BackupRow(backup: b, busy: o.job != nil || transfer.isRunning,
                          restore: { restoring = b }, unlock: { unlocking = b }, download: { downloading = b }, delete: { deleting = b })
                    .confirmationDialog("Delete this backup?", isPresented: $deleting.holds(b), titleVisibility: .visible, presenting: deleting) { b in
                        Button("Delete", role: .destructive) { run { try await store.api.deleteBackup(b.id) } }
                    } message: { b in
                        Text("Permanently removes the backup from \(b.createdAt.formatted(date: .abbreviated, time: .shortened)). This cannot be undone.")
                    }
            }
            if folds {
                RowDivider(inset: inset)
                FoldRow(title: showsAll ? String(localized: "Show Fewer") : String(localized: "Show \(o.backups.count - 3) More"), inset: inset) { Motion.toggle(opening: !showsAll) { showsAll.toggle() } }
            }
            if transfer.direction == .down {
                RowDivider()
                transferRow(String(localized: "Downloading backup…"))
            }
            if let done = transfer.done, transfer.direction == nil { RowDivider(); note(done) }
            }
        }
        if let e = transfer.error { ErrorMessageView(e) }
    }

    private func transferRow(_ title: String) -> some View {
        HStack(spacing: Space.m) {
            VStack(alignment: .leading, spacing: 6) {
                Text(title).font(.acornBody).foregroundStyle(AcornColor.ink)
                ProgressView(value: transfer.progress).tint(AcornColor.accent)
            }
            Button("Cancel") { transfer.cancel() }.buttonStyle(.acornSecondary(small: true))
        }
        .padding(Space.m)
        .accessibilityElement(children: .contain)
    }

    private func note(_ text: String) -> some View {
        Label(text, systemImage: "checkmark.circle.fill").font(.acornCallout).foregroundStyle(AcornColor.moss)
            .fixedSize(horizontal: false, vertical: true)
            .padding(Space.m)
    }

    private var fromFile: some View {
        SettingsGroup {
            if transfer.direction == .up {
                transferRow(String(localized: "Uploading backup…"))
            } else {
                SettingsRow(title: String(localized: "Restore from a file"), subtitle: String(localized: "Also lets you move from another server.")) {
                    Button("Choose File…") { choosesFile = true }.buttonStyle(.acornSecondary(small: true))
                        .disabled(transfer.isRunning || store.backups?.job != nil)
                        .accessibilityIdentifier("backup.upload")
                }
            }
        }
    }

    // MARK: Words

    /// Seconds would be wrong a moment later: the page does not count along.
    private static func ago(_ date: Date) -> String {
        date.timeIntervalSinceNow > -60 ? String(localized: "just now") : date.formatted(.relative(presentation: .named))
    }

    static func size(_ bytes: Int64) -> String {
        let f = ByteCountFormatter()
        f.allowsNonnumericFormatting = false // "0 bytes", not "Zero KB"
        return f.string(fromByteCount: bytes)
    }
    static func limit(_ bytes: Int64) -> String { ByteCountFormatter.string(fromByteCount: bytes, countStyle: .memory) }
    static func name(_ e: BackupSettings.Every) -> String {
        switch e {
        case .off: String(localized: "Off")
        case .daily: String(localized: "Every day")
        case .weekly: String(localized: "Every week")
        }
    }
    static func count(_ n: Int) -> String { n == 1 ? String(localized: "Last one") : String(localized: "Last \(n)") }
    static func clock(_ time: String) -> String {
        let p = time.split(separator: ":").compactMap { Int($0) }
        guard p.count == 2, let d = Calendar.current.date(bySettingHour: p[0], minute: p[1], second: 0, of: .now) else { return time }
        return d.formatted(date: .omitted, time: .shortened)
    }
    /// Every hour, half past, and the chosen time.
    static func times(with chosen: String) -> [String] { Set((0..<24).map { String(format: "%02d:30", $0) } + [chosen]).sorted() }
}

/// What runs now: a backup or a restore, with its step.
struct BackupJobRow: View {
    var job: BackupJob
    var cancel: () -> Void

    var body: some View {
        HStack(spacing: Space.m) {
            VStack(alignment: .leading, spacing: 6) {
                Text(job.kind.title).font(.acornBody).foregroundStyle(AcornColor.ink)
                ProgressView(value: min(1, job.progress)).tint(AcornColor.accent)
                Text(job.step).font(.acornCaption).foregroundStyle(AcornColor.inkSecondary).fixedSize(horizontal: false, vertical: true)
            }
            if job.canCancel { Button("Cancel", action: cancel).buttonStyle(.acornSecondary(small: true)) }
        }
        .padding(Space.m)
        .accessibilityElement(children: .contain)
        .accessibilityIdentifier("backup.job")
    }
}

struct BackupRow: View {
    var backup: Backup
    var busy: Bool
    var restore: () -> Void
    var unlock: () -> Void
    var download: () -> Void
    var delete: () -> Void

    var body: some View {
        HStack(spacing: Space.m) {
            SymbolTile(backup.locked ? "lock.fill" : backup.kind.symbol, tint: backup.problem != nil ? AcornColor.rust : backup.kind.tint)
            VStack(alignment: .leading, spacing: 2) {
                Text(title).font(.acornBody).foregroundStyle(AcornColor.ink)
                Text(detail).font(.acornCaption).foregroundStyle(AcornColor.inkSecondary)
                if let p = backup.problem { Text(p).font(.acornCaption).foregroundStyle(AcornColor.rust) }
            }
            .fixedSize(horizontal: false, vertical: true)
            Spacer(minLength: Space.s)
            Menu { items } label: {
                Image(systemName: "ellipsis").frame(width: textScaled(26), height: textScaled(26)).contentShape(Rectangle())
            }
            .menuStyle(.button).buttonStyle(.acornIcon(size: 26)).menuIndicator(.hidden).fixedSize().fingerMenu()
            .disabled(busy)
            .accessibilityLabel("Actions for the backup of \(title)")
            .accessibilityIdentifier("backup.menu")
        }
        .groupRow(vertical: Space.s + 2)
        .contentShape(Rectangle())
        .contextMenu { if !busy { items } }
        .accessibilityElement(children: .contain)
    }

    @ViewBuilder private var items: some View {
        if backup.locked {
            Button("Unlock…", systemImage: "lock.open", action: unlock)
        } else {
            Button("Restore…", systemImage: "arrow.counterclockwise", action: restore).disabled(backup.problem != nil)
            Button("Download…", systemImage: "square.and.arrow.down", action: download)
        }
        Divider()
        Button("Delete…", systemImage: "trash", role: .destructive, action: delete)
    }

    private var made: Date { backup.manifest?.createdAt ?? backup.createdAt }
    private var title: String { made.formatted(date: .abbreviated, time: .shortened) }
    private var detail: String {
        var parts = [backup.kind.title, BackupSettingsView.size(backup.size)]
        if backup.locked { parts.append(String(localized: "password-protected")) }
        if let t = backup.manifest?.totals { parts.append((t.bots == 1 ? String(localized: "1 bot") : String(localized: "\(t.bots) bots")) + ", " + (t.messages == 1 ? String(localized: "1 message") : String(localized: "\(t.messages) messages"))) }
        if backup.kind == .uploaded, let s = backup.manifest?.serverName, !s.isEmpty { parts.append(String(localized: "from \(s)")) }
        return parts.joined(separator: " · ")
    }
}

extension BackupJob.Kind {
    var title: LocalizedStringKey {
        switch self {
        case .backup, .auto: "Creating backup"
        case .restore: "Restoring backup"
        case .upload: "Reading backup file"
        case .copy: "Uploading offsite backup"
        case .fetch: "Fetching offsite backup"
        }
    }
}

extension Backup.Kind {
    var title: String {
        switch self {
        case .manual: String(localized: "Manual")
        case .auto: String(localized: "Automatic")
        case .safety: String(localized: "Pre-restore safety copy")
        case .uploaded: String(localized: "From a file")
        }
    }
    var symbol: String {
        switch self {
        case .manual: "externaldrive"
        case .auto: "clock"
        case .safety: "lifepreserver"
        case .uploaded: "doc"
        }
    }
    var tint: Color {
        switch self {
        case .manual: AcornColor.accent
        case .auto: AcornColor.moss
        case .safety: AcornColor.amber
        case .uploaded: AcornColor.sky
        }
    }
}

// MARK: - Sheets

/// Says what a restore does and asks once more.
struct BackupRestoreSheet: View {
    var backup: Backup
    var restore: () -> Void
    @Environment(\.dismiss) private var dismiss
    @State private var agrees = false

    var body: some View {
        let made = (backup.manifest?.createdAt ?? backup.createdAt).formatted(date: .abbreviated, time: .shortened)
        SheetScaffold(String(localized: "Restore This Backup?"), size: CGSize(width: 540, height: 520),
                      confirm: SheetConfirm(String(localized: "Restore"), disabled: !agrees) { dismiss(); restore() }) {
            ScrollView {
                VStack(alignment: .leading, spacing: 18) {
                    VStack(alignment: .leading, spacing: 4) {
                        Text(made).font(.acornHeadline).foregroundStyle(AcornColor.ink)
                        if let m = backup.manifest { Text(Self.holds(m)).font(.acornCallout).foregroundStyle(AcornColor.inkSecondary) }
                    }
                    VStack(alignment: .leading, spacing: 12) {
                        point("clock.arrow.circlepath", AcornColor.rust, String(localized: "Reverts the server to this point. Newer messages, files, and changes will be lost."))
                        point("lifepreserver", AcornColor.moss, String(localized: "A safety backup of the current state is created first so you can roll back."))
                        point("pause.circle", AcornColor.sky, String(localized: "Acorn restarts briefly and stops active bots."))
                        point("calendar.badge.clock", AcornColor.sky, String(localized: "Missed routines won’t catch up; they resume on schedule."))
                        point("laptopcomputer.and.iphone", AcornColor.sky, String(localized: "Your devices stay signed in."))
                        if let m = backup.manifest, !m.hasKey {
                            point("key", AcornColor.amber, String(localized: "The vault key isn’t included (it’s configured on the server). Secrets require a server with the same key."))
                        }
                    }
                    Toggle(isOn: $agrees) {
                        Text("Replace everything on the server with this backup").font(.acornBody.weight(.medium)).foregroundStyle(AcornColor.ink)
                            .fixedSize(horizontal: false, vertical: true)
                    }
                    #if os(macOS)
                    .toggleStyle(.checkbox)
                    #endif
                    .tint(AcornColor.rust)
                    .padding(Space.m).frame(maxWidth: .infinity, alignment: .leading)
                    .acornGroup()
                    .accessibilityIdentifier("backup.restore.agree")
                }
                .padding(24)
            }
        }
    }

    static func holds(_ m: BackupManifest) -> String {
        func n(_ c: Int, _ one: String, _ many: (String) -> String) -> String? { c == 0 ? nil : c == 1 ? one : many(c.formatted()) }
        let t = m.totals
        return [n(t.bots, String(localized: "1 bot")) { String(localized: "\($0) bots") }, n(t.groups, String(localized: "1 group")) { String(localized: "\($0) groups") }, n(t.messages, String(localized: "1 message")) { String(localized: "\($0) messages") },
                n(t.routines, String(localized: "1 routine")) { String(localized: "\($0) routines") }, n(t.memories, String(localized: "1 memory")) { String(localized: "\($0) memories") }, n(t.pages, String(localized: "1 page")) { String(localized: "\($0) pages") },
                n(t.secrets, String(localized: "1 secret")) { String(localized: "\($0) secrets") }, n(m.files, String(localized: "1 file")) { String(localized: "\($0) files") }]
            .compactMap { $0 }.joined(separator: " · ")
    }

    private func point(_ symbol: String, _ tint: Color, _ text: String) -> some View {
        HStack(alignment: .firstTextBaseline, spacing: 10) {
            Image(systemName: symbol).font(.system(size: 13, weight: .semibold)).foregroundStyle(tint).frame(width: textScaled(20)).accessibilityHidden(true)
            Text(text).font(.acornBody).foregroundStyle(AcornColor.ink).fixedSize(horizontal: false, vertical: true)
        }
    }
}

/// Asks for a password for a downloaded copy; without one it is readable by
/// anyone who has the file.
struct BackupDownloadSheet: View {
    var backup: Backup
    @Environment(AcornStore.self) private var store
    @Environment(\.dismiss) private var dismiss
    @State private var protects = true
    @State private var password = NewPassword()

    private var ready: Bool { !protects || password.isReady }
    private var problem: String? { protects ? password.problem : nil }

    var body: some View {
        SheetScaffold(String(localized: "Download Backup"), size: CGSize(width: 480, height: 420), confirm: SheetConfirm(String(localized: "Download"), disabled: !ready, action: start)) {
            Form {
                Section {
                    Toggle("Encrypt with password", isOn: $protects.animation(Motion.standard)).tint(AcornColor.moss)
                    if protects {
                        NewPasswordFields(password: $password, identifier: "backup.password")
                    }
                } footer: {
                    Text(note).foregroundStyle(problem == nil ? AcornColor.inkSecondary : AcornColor.rust)
                        .fixedSize(horizontal: false, vertical: true)
                }
            }
            .formStyle(.grouped)
        }
    }

    private var note: String {
        if !protects { return String(localized: "Contains your secrets, credentials, and chats unencrypted. Anyone with this file can read them.") }
        return problem ?? String(localized: "Encrypts your secrets, credentials, and chats. Lost passwords cannot be recovered. Store it safely.")
    }

    private func start() {
        let password = protects ? password.text : ""
        #if os(macOS)
        let panel = NSSavePanel()
        panel.nameFieldStringValue = "Acorn \((backup.manifest?.createdAt ?? backup.createdAt).formatted(.iso8601.year().month().day())).acornbackup"
        panel.canCreateDirectories = true
        dismiss()
        panel.begin { r in
            guard r == .OK, let url = panel.url else { return }
            BackupTransfer.shared.download(backup, password: password, target: url, api: store.api)
        }
        #else
        dismiss()
        BackupTransfer.shared.download(backup, password: password, target: nil, api: store.api)
        #endif
    }
}

struct BackupUnlockSheet: View {
    var backup: Backup
    @Environment(AcornStore.self) private var store
    @Environment(\.dismiss) private var dismiss
    @State private var password = ""
    @State private var working = false
    @State private var error: AcornError?

    var body: some View {
        SheetScaffold(String(localized: "Unlock Backup"), size: CGSize(width: 460, height: 320), confirm: SheetConfirm(String(localized: "Unlock"), disabled: password.isEmpty || working, action: unlock)) {
            Form {
                Section {
                    SecureField("Password", text: $password).onSubmit(unlock).accessibilityIdentifier("backup.unlock.password")
                } footer: {
                    Text("Enter the password used when downloading this backup.")
                        .fixedSize(horizontal: false, vertical: true)
                }
                if working { Section { HStack { ProgressView().controlSize(.small); Text("Unlocking…").font(.acornCallout) } } }
                if let error { Section { ErrorMessageView(error) } }
            }
            .formStyle(.grouped)
        }
    }

    private func unlock() {
        guard !password.isEmpty, !working else { return }
        working = true
        error = nil
        Task {
            defer { working = false }
            do {
                _ = try await store.api.unlockBackup(backup.id, password: password)
                try? await store.refreshBackups()
                dismiss()
            } catch { self.error = AcornError.from(error) }
        }
    }
}
