import SwiftUI

/// Settings › Storage: what takes the room on the disk of the server.
struct StorageSettings: View {
    @Environment(AcornStore.self) private var store
    @State private var storage: ServerStorage?
    @State private var error: AcornError?

    var body: some View {
        VStack(alignment: .leading, spacing: 22) {
            if let disk = store.disk, disk.level != .ok { LowDiskCard(disk: disk) }
            if let storage {
                StorageView(storage: storage)
            } else if let error {
                ErrorMessageView(error) { Task { await load() } }
            } else {
                SkeletonRows(count: 4, avatar: false)
            }
            SettingsGroup { SettingsPageLink(section: .deleted, value: store.deletedThings.flatMap { $0.isEmpty ? nil : $0.count.formatted() }) }
        }
        .task(id: store.streamState == .connected) { if storage == nil || store.streamState == .connected { await load() } }
    }

    private func load() async {
        try? await store.loadDeleted()
        do { storage = try await store.api.storage(); error = nil } catch {
            let e = AcornError.from(error)
            if e.code != "cancelled" { self.error = e }
        }
    }
}

/// Less room than the server needs: said on Settings › Storage and Backups.
struct LowDiskCard: View {
    var disk: ServerDisk

    var body: some View {
        let tint = disk.level == .critical ? AcornColor.rust : AcornColor.amber
        HStack(alignment: .top, spacing: Space.m) {
            Image(systemName: "externaldrive.badge.exclamationmark").font(.system(size: 16, weight: .semibold)).foregroundStyle(tint)
                .accessibilityHidden(true)
            VStack(alignment: .leading, spacing: 3) {
                Text(disk.level == .critical ? "The server’s disk is almost full" : "The server’s disk is getting full").font(.acornBody.weight(.semibold)).foregroundStyle(AcornColor.ink)
                Text([String(localized: "\(BackupSettingsView.size(disk.free)) of \(BackupSettingsView.size(disk.total)) is free."),
                          disk.level == .critical ? String(localized: "Bots may stop working soon, and no backup can be made.") : nil,
                          String(localized: "Delete old backups and files, or make the disk larger.")].compactMap(\.self).joined(separator: " "))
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

/// How full the disk is, and what of it is Acorn's.
struct StorageView: View {
    var storage: ServerStorage

    var body: some View {
        let d = storage.disk, others = max(0, d.total - d.free - storage.used)
        let parts = storage.parts.filter { $0.bytes > 0 }.sorted { $0.bytes > $1.bytes }
        SettingsGroup {
            VStack(alignment: .leading, spacing: Space.m) {
                HStack(alignment: .firstTextBaseline) {
                    Text("Server disk").font(.acornBody).foregroundStyle(AcornColor.ink)
                    Spacer()
                    Text("\(BackupSettingsView.size(d.free)) free of \(BackupSettingsView.size(d.total))").font(.acornCallout).foregroundStyle(AcornColor.inkSecondary)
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
                HStack(spacing: Space.l) {
                    key(String(localized: "Acorn"), storage.used, AcornColor.accent)
                    key(String(localized: "Other"), others, AcornColor.inkTertiary)
                }
            }
            .groupRow(vertical: Space.m)
        }
        SettingsGroup(String(localized: "Acorn")) {
            ForEach(Array(parts.enumerated()), id: \.element.id) { i, p in
                if i > 0 { RowDivider() }
                SettingsRow(title: p.title) {
                    Text(BackupSettingsView.size(p.bytes)).font(.acornCallout.monospacedDigit()).foregroundStyle(AcornColor.inkSecondary)
                }
            }
        }
    }

    private func key(_ title: String, _ bytes: Int64, _ tint: Color) -> some View {
        HStack(spacing: 6) {
            Circle().fill(tint).frame(width: 7, height: 7).accessibilityHidden(true)
            Text("\(title) \(BackupSettingsView.size(bytes))").font(.acornCaption).foregroundStyle(AcornColor.inkSecondary)
        }
        .accessibilityElement(children: .combine)
    }
}
