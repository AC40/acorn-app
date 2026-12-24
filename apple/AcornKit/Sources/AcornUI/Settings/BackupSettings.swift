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

    #if DEBUG
    /// Pictures and tests.
    func show(_ d: Direction?, _ p: Double = 0) { direction = d; progress = p }
    #endif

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
            let folder = FileManager.default.temporaryDirectory.appendingPathComponent("AcornBackup-\(UUID().uuidString)")
            let file = try await api.downloadBackup(backup, password: password, to: folder) { self.progress = $0 }
            #if os(macOS)
            guard let target else { return nil }
            _ = try? FileManager.default.removeItem(at: target)
            try FileManager.default.moveItem(at: file, to: target)
            try? FileManager.default.removeItem(at: folder)
            return "Saved as \(target.lastPathComponent)."
            #else
            FileExport.share([file])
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
            return b.locked ? "The file is on the server. It needs its password before you can restore it." : "The file is on the server. Choose Restore in its menu to put it back."
        }
    }
}

/// Settings › Backup & Storage.
struct BackupSettingsView: View {
    @Environment(AcornStore.self) private var store
    @State private var error: AcornError?
    @State private var storage: ServerStorage?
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
                fromFile
                disk
            } else if let error {
                if error.code == "not_found" || error.code == "not_configured" {
                    EmptyStateView(symbol: "externaldrive.badge.xmark", title: "No backups on this server", message: "This server is older than backups. Update it with “acorn update”, then look here again.")
                } else {
                    ErrorMessageView(error) { Task { await load() } }
                }
            } else {
                SkeletonRows(count: 4, avatar: false)
            }
            SettingsGroup { SettingsPageLink(section: .deleted) }
        }
        .animation(Motion.gentle(Motion.standard), value: store.backups?.job == nil)
        .task { await load() }
        .onDisappear { if !transfer.isRunning { transfer.clear() } }
        .sheet(item: $downloading) { BackupDownloadSheet(backup: $0) }
        .sheet(item: $restoring) { b in BackupRestoreSheet(backup: b) { run { try await store.api.restoreBackup(b.id) } } }
        .sheet(item: $unlocking) { BackupUnlockSheet(backup: $0) }
        .fileImporter(isPresented: $choosesFile, allowedContentTypes: [Self.fileType, .data]) { result in
            if case .success(let url) = result { transfer.upload(url, store: store) }
        }
        .confirmationDialog("Delete this backup?", isPresented: Binding(get: { deleting != nil }, set: { if !$0 { deleting = nil } }), titleVisibility: .visible, presenting: deleting) { b in
            Button("Delete", role: .destructive) { run { try await store.api.deleteBackup(b.id) } }
        } message: { b in
            Text("The backup of \(b.createdAt.formatted(date: .abbreviated, time: .shortened)) is removed from the server. This cannot be undone.")
        }
        .accessibilityIdentifier("settings.backup.page")
    }

    private func load() async {
        do { try await store.refreshBackups(); error = nil } catch { self.error = AcornError.from(error) }
        storage = try? await store.api.storage()
    }

    private func run(_ work: @escaping () async throws -> BackupOverview) {
        error = nil
        Task {
            do { store.setBackups(try await work()) } catch { self.error = AcornError.from(error) }
        }
    }

    // MARK: Now

    private func now(_ o: BackupOverview) -> some View {
        SettingsGroup("Back up now", footer: "A backup holds everything: bots, chats, memory, files, routines and settings. It also holds your **secrets and sign-ins**, so keep downloaded copies safe.") {
            if let job = o.job {
                BackupJobRow(job: job) { run { try await store.api.cancelBackup(); return try await store.api.backups() } }
            } else {
                SettingsRow(icon: "externaldrive.fill.badge.checkmark", iconTint: newest(o) == nil ? AcornColor.amber : AcornColor.moss,
                            title: newest(o).map { "Last backup \(Self.ago($0.createdAt))" } ?? "No backup yet",
                            subtitle: newest(o).map { "\($0.createdAt.formatted(date: .abbreviated, time: .shortened)) · \(Self.size($0.size))" } ?? "The first one takes a moment.") {
                    Button("Back Up Now") { run { try await store.api.startBackup() } }
                        .buttonStyle(.acornPrimary(small: true))
                        .accessibilityIdentifier("backup.now")
                }
            }
            if o.job == nil, let last = o.last, !last.ok {
                RowDivider()
                outcome(last, title: last.kind == "restore" ? "The last restore did not work" : "The last backup did not work")
            }
            if o.job == nil, let r = o.lastRestore, r.ok, r.at > .now.addingTimeInterval(-86_400) {
                RowDivider()
                outcome(r, title: "A backup was restored \(Self.ago(r.at))")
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
                    Text("Not in it: \(s.prefix(3).joined(separator: ", "))\(s.count > 3 ? " and \(s.count - 3) more" : "")").font(.acornCaption).foregroundStyle(AcornColor.inkSecondary)
                }
            }
            .fixedSize(horizontal: false, vertical: true)
            Spacer(minLength: 0)
        }
        .padding(.horizontal, Space.m).padding(.vertical, Space.s + 2)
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
        return SettingsGroup("Automatic backups", footer: s.every == .off ? "They are off. Backups lie on the same disk as the server: download one now and then, so that you still have it if the disk breaks." : "Older automatic backups are deleted when there are more than you keep, or when the room is used up. Backups lie on the same disk as the server: download one now and then.") {
            SettingsRow(title: "Back up", subtitle: next(o)) {
                ChoicePicker("Back up", value: Self.name(s.every), selection: Binding(get: { s.every }, set: { v in set { $0.every = v } })) {
                    ForEach(BackupSettings.Every.allCases, id: \.self) { Text(Self.name($0)).tag($0) }
                }
                .accessibilityIdentifier("backup.every")
            }
            if s.every != .off {
                if s.every == .weekly {
                    RowDivider()
                    SettingsRow(title: "Day") {
                        ChoicePicker("Day", value: Calendar.current.weekdaySymbols[s.weekday % 7], selection: Binding(get: { s.weekday }, set: { v in set { $0.weekday = v } })) {
                            ForEach(0..<7, id: \.self) { Text(Calendar.current.weekdaySymbols[$0]).tag($0) }
                        }
                    }
                }
                RowDivider()
                SettingsRow(title: "Time") {
                    ChoicePicker("Time", value: Self.clock(s.time), selection: Binding(get: { s.time }, set: { v in set { $0.time = v } })) {
                        ForEach(Self.times(with: s.time), id: \.self) { Text(Self.clock($0)).tag($0) }
                    }
                }
            }
            RowDivider()
            SettingsRow(title: "Keep", subtitle: "Automatic backups. Those you make yourself stay until you delete them.") {
                ChoicePicker("Keep", value: Self.count(s.keep), selection: Binding(get: { s.keep }, set: { v in set { $0.keep = v } })) {
                    ForEach(Set([1, 3, 5, 7, 14, 30, 60, s.keep]).sorted(), id: \.self) { Text(Self.count($0)).tag($0) }
                }
                .accessibilityIdentifier("backup.keep")
            }
            RowDivider()
            SettingsRow(title: "Room for all backups", subtitle: "Used: \(Self.size(o.used)). A backup that would go over it is not made.") {
                ChoicePicker("Room for all backups", value: Self.limit(s.maxBytes), selection: Binding(get: { s.maxBytes }, set: { v in set { $0.maxBytes = v } })) {
                    ForEach(Set([1, 2, 5, 10, 20, 50, 100].map { Int64($0) << 30 } + [s.maxBytes]).sorted(), id: \.self) { Text(Self.limit($0)).tag($0) }
                }
            }
        }
    }

    private func next(_ o: BackupOverview) -> String? {
        guard o.settings.every != .off, let at = o.nextAt else { return nil }
        return "Next: " + at.formatted(.dateTime.weekday(.wide).day().month(.wide).hour().minute())
    }

    // MARK: List

    @ViewBuilder private func list(_ o: BackupOverview) -> some View {
        SettingsGroup("Backups") {
            if o.backups.isEmpty {
                Text("Backups you make show here. You can restore or download them.")
                    .font(.acornCallout).foregroundStyle(AcornColor.inkSecondary).fixedSize(horizontal: false, vertical: true)
                    .padding(Space.m)
            }
            ForEach(Array(o.backups.enumerated()), id: \.element.id) { i, b in
                if i > 0 { RowDivider(inset: 24 + textScaled(28)) }
                BackupRow(backup: b, busy: o.job != nil || transfer.isRunning,
                          restore: { restoring = b }, unlock: { unlocking = b }, download: { downloading = b }, delete: { deleting = b })
            }
            if transfer.direction == .down {
                RowDivider()
                transferRow("Downloading the backup…")
            }
            if let done = transfer.done, transfer.direction == nil { RowDivider(); note(done) }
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
        SettingsGroup("From a file", footer: "Move to a new server: download a backup from the old one, then choose it here. Nothing changes until you restore it.") {
            if transfer.direction == .up {
                transferRow("Sending the file to the server…")
            } else {
                SettingsRow(icon: "square.and.arrow.up", iconTint: AcornColor.sky, title: "Use a downloaded backup", subtitle: "A file that ends in .acornbackup") {
                    Button("Choose File…") { choosesFile = true }.buttonStyle(.acornSecondary(small: true))
                        .disabled(transfer.isRunning || store.backups?.job != nil)
                        .accessibilityIdentifier("backup.upload")
                }
            }
        }
    }

    @ViewBuilder private var disk: some View {
        if let storage {
            SettingsGroup("Disk of the server", footer: "Acorn tells you in the Inbox when less than \(Self.size(storage.disk.warnBelow)) is free.") {
                StorageView(storage: storage)
            }
        }
    }

    // MARK: Words

    /// Seconds would be wrong a moment later: the page does not count along.
    private static func ago(_ date: Date) -> String {
        date.timeIntervalSinceNow > -60 ? "just now" : date.formatted(.relative(presentation: .named))
    }

    static func size(_ bytes: Int64) -> String {
        let f = ByteCountFormatter()
        f.allowsNonnumericFormatting = false // "0 bytes", not "Zero KB"
        return f.string(fromByteCount: bytes)
    }
    static func limit(_ bytes: Int64) -> String { ByteCountFormatter.string(fromByteCount: bytes, countStyle: .memory) }
    static func name(_ e: BackupSettings.Every) -> String {
        switch e {
        case .off: "Off"
        case .daily: "Every day"
        case .weekly: "Every week"
        }
    }
    static func count(_ n: Int) -> String { n == 1 ? "The last one" : "The last \(n)" }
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
                Text(job.kind == .restore ? "Restoring a backup" : job.kind == .upload ? "Reading a file" : "Making a backup").font(.acornBody).foregroundStyle(AcornColor.ink)
                if job.progress > 0 { ProgressView(value: min(1, job.progress)).tint(AcornColor.accent) } else { ProgressView(value: 0).tint(AcornColor.accent) }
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
            .menuStyle(.button).buttonStyle(.acornIcon(size: 26)).menuIndicator(.hidden).fixedSize()
            .disabled(busy)
            .accessibilityLabel("Actions for the backup of \(title)")
            .accessibilityIdentifier("backup.menu")
        }
        .padding(.horizontal, Space.m).padding(.vertical, Space.s + 2)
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
        if backup.locked { parts.append("locked with a password") }
        if let t = backup.manifest?.totals { parts.append("\(t.bots) bot\(t.bots == 1 ? "" : "s"), \(t.messages.formatted()) message\(t.messages == 1 ? "" : "s")") }
        if backup.kind == .uploaded, let s = backup.manifest?.serverName, !s.isEmpty { parts.append("from \(s)") }
        return parts.joined(separator: " · ")
    }
}

extension Backup.Kind {
    var title: String {
        switch self {
        case .manual: "Made by you"
        case .auto: "Automatic"
        case .safety: "Safety copy before a restore"
        case .uploaded: "From a file"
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

/// Less room than the server needs: said on this page and on Server & Devices.
struct LowDiskCard: View {
    var disk: ServerDisk

    var body: some View {
        let tint = disk.level == .critical ? AcornColor.rust : AcornColor.amber
        HStack(alignment: .top, spacing: Space.m) {
            Image(systemName: "externaldrive.badge.exclamationmark").font(.system(size: 16, weight: .semibold)).foregroundStyle(tint)
                .accessibilityHidden(true)
            VStack(alignment: .leading, spacing: 3) {
                Text(disk.level == .critical ? "The server’s disk is almost full" : "The server’s disk is getting full").font(.acornBody.weight(.semibold)).foregroundStyle(AcornColor.ink)
                Text("\(BackupSettingsView.size(disk.free)) of \(BackupSettingsView.size(disk.total)) is free. \(disk.level == .critical ? "Bots may stop working soon, and no backup can be made. " : "")Delete old backups and files, or make the disk larger.")
                    .font(.acornCallout).foregroundStyle(AcornColor.inkSecondary)
            }
            .fixedSize(horizontal: false, vertical: true)
            Spacer(minLength: 0)
        }
        .padding(Space.m)
        .acornSurface(tint.opacity(0.10), stroke: tint.opacity(0.35))
        .accessibilityElement(children: .combine)
        .accessibilityIdentifier("disk.low")
    }
}

/// How full the disk is and what of it is Acorn's.
struct StorageView: View {
    var storage: ServerStorage

    var body: some View {
        let d = storage.disk
        let others = max(0, d.total - d.free - storage.used)
        VStack(alignment: .leading, spacing: Space.m) {
            HStack(alignment: .firstTextBaseline) {
                Text("\(BackupSettingsView.size(d.free)) free").font(.acornBody.weight(.semibold)).foregroundStyle(AcornColor.ink)
                Spacer()
                Text("of \(BackupSettingsView.size(d.total))").font(.acornCaption).foregroundStyle(AcornColor.inkSecondary)
            }
            GeometryReader { g in
                HStack(spacing: 0) {
                    let w = g.size.width / CGFloat(max(d.total, 1))
                    Rectangle().fill(AcornColor.accent).frame(width: max(storage.used > 0 ? 3 : 0, w * CGFloat(storage.used)))
                    Rectangle().fill(AcornColor.inkTertiary.opacity(0.55)).frame(width: w * CGFloat(others))
                    Spacer(minLength: 0)
                }
                .background(AcornColor.sunken)
                .clipShape(Capsule())
            }
            .frame(height: 8)
            .accessibilityHidden(true)
            VStack(alignment: .leading, spacing: 7) {
                ForEach(storage.parts.filter { $0.bytes > 0 }.sorted { $0.bytes > $1.bytes }) { p in line(p.title, p.bytes, AcornColor.accent) }
                line("Other things on this disk", others, AcornColor.inkTertiary)
            }
        }
        .padding(Space.m)
    }

    private func line(_ title: String, _ bytes: Int64, _ tint: Color) -> some View {
        HStack(spacing: 8) {
            Circle().fill(tint).frame(width: 6, height: 6).accessibilityHidden(true)
            Text(title).font(.acornCallout).foregroundStyle(AcornColor.ink)
            Spacer(minLength: Space.s)
            Text(BackupSettingsView.size(bytes)).font(.acornCallout.monospacedDigit()).foregroundStyle(AcornColor.inkSecondary)
        }
        .accessibilityElement(children: .combine)
    }
}

// MARK: - Sheets

/// Says what a restore does and asks once more.
struct BackupRestoreSheet: View {
    var backup: Backup
    var restore: () -> Void
    @Environment(\.dismiss) private var dismiss
    @State private var agrees = false

    init(backup: Backup, restore: @escaping () -> Void) {
        self.backup = backup
        self.restore = restore
    }

    var body: some View {
        let made = (backup.manifest?.createdAt ?? backup.createdAt).formatted(date: .abbreviated, time: .shortened)
        SheetScaffold("Restore This Backup?", size: CGSize(width: 540, height: 520),
                      confirm: SheetConfirm("Restore", disabled: !agrees) { dismiss(); restore() }) {
            ScrollView {
                VStack(alignment: .leading, spacing: 18) {
                    VStack(alignment: .leading, spacing: 4) {
                        Text(made).font(.acornHeadline).foregroundStyle(AcornColor.ink)
                        if let m = backup.manifest { Text(Self.holds(m)).font(.acornCallout).foregroundStyle(AcornColor.inkSecondary) }
                    }
                    VStack(alignment: .leading, spacing: 12) {
                        point("clock.arrow.circlepath", AcornColor.rust, "Everything goes back to that moment. Messages, files and changes from after it are no longer there.")
                        point("lifepreserver", AcornColor.moss, "First, the server makes a safety copy of how things are now. You find it in the list, so you can go back.")
                        point("pause.circle", AcornColor.sky, "Acorn is away for a short time. Bots that work now stop.")
                        point("calendar.badge.clock", AcornColor.sky, "Routines that were due in the meantime do not run. They go on at their next time.")
                        point("laptopcomputer.and.iphone", AcornColor.sky, "Your devices stay signed in.")
                        if let m = backup.manifest, !m.hasKey {
                            point("key", AcornColor.amber, "The key of the secrets is not in this backup: it was set on the server itself. Secrets work only on a server with the same key.")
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
                    .acornSurface()
                    .accessibilityIdentifier("backup.restore.agree")
                }
                .padding(24)
            }
        }
    }

    static func holds(_ m: BackupManifest) -> String {
        func n(_ c: Int, _ one: String, _ many: String) -> String? { c == 0 ? nil : c == 1 ? "1 \(one)" : "\(c.formatted()) \(many)" }
        let t = m.totals
        return [n(t.bots, "bot", "bots"), n(t.groups, "group", "groups"), n(t.messages, "message", "messages"), n(t.routines, "routine", "routines"),
                n(t.memories, "memory", "memories"), n(t.pages, "page", "pages"), n(t.secrets, "secret", "secrets"), n(m.files, "file", "files")]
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
    @State private var password = ""
    @State private var again = ""

    private var ready: Bool { !protects || (password.count >= 8 && password == again) }

    var body: some View {
        SheetScaffold("Download Backup", size: CGSize(width: 480, height: 420), confirm: SheetConfirm("Download", disabled: !ready, action: start)) {
            Form {
                Section {
                    Toggle("Protect it with a password", isOn: $protects.animation(Motion.gentle(Motion.standard))).tint(AcornColor.moss)
                    if protects {
                        SecureField("Password", text: $password).textContentType(.newPassword).accessibilityIdentifier("backup.password")
                        SecureField("Again", text: $again).textContentType(.newPassword).accessibilityIdentifier("backup.password.again")
                    }
                } footer: {
                    Text(note).foregroundStyle(protects && !hint.isEmpty ? AcornColor.rust : AcornColor.inkSecondary)
                        .fixedSize(horizontal: false, vertical: true)
                }
            }
            .formStyle(.grouped)
        }
    }

    private var hint: String {
        if !password.isEmpty, password.count < 8 { return "Use at least 8 characters." }
        if !again.isEmpty, again != password { return "The two passwords are not the same." }
        return ""
    }

    private var note: String {
        if !protects { return "The file holds your secrets, sign-ins and chats. Anyone who gets it can read them." }
        return hint.isEmpty ? "The file holds your secrets, sign-ins and chats. Nobody can open it without the password, and nobody can find the password again: keep it safe." : hint
    }

    private func start() {
        let password = protects ? password : ""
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
        SheetScaffold("Unlock Backup", size: CGSize(width: 460, height: 320), confirm: SheetConfirm("Unlock", disabled: password.isEmpty || working, action: unlock)) {
            Form {
                Section {
                    SecureField("Password", text: $password).onSubmit(unlock).accessibilityIdentifier("backup.unlock.password")
                } footer: {
                    Text("The password you chose when you downloaded this backup. After that you can restore it.")
                        .fixedSize(horizontal: false, vertical: true)
                }
                if working { Section { HStack { ProgressView().controlSize(.small); Text("Opening the file…").font(.acornCallout) } } }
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
