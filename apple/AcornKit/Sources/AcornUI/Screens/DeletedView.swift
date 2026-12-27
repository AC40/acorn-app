import SwiftUI

/// Settings › Storage › Recently Deleted: what can still come back, newest first.
struct DeletedView: View {
    @Environment(AppModel.self) private var app
    @Environment(AcornStore.self) private var store
    @State private var error: AcornError?
    @State private var loading = false
    @State private var working: Set<String> = []
    @State private var removing: DeletedThing?
    /// What the last restore changed or said.
    @State private var note: String?

    var body: some View {
        VStack(alignment: .leading, spacing: 16) {
            if let note {
                Label(note, systemImage: "checkmark.circle.fill").font(.acornCallout).foregroundStyle(AcornColor.moss)
                    .fixedSize(horizontal: false, vertical: true)
            }
            if let error {
                ErrorMessageView(error, retry: store.deletedThings == nil ? { Task { await load() } } : nil)
            }
            if let things = store.deletedThings {
                if things.isEmpty {
                    EmptyStateView(symbol: "trash", title: String(localized: "Nothing deleted"), message: String(localized: "Deleted bots, groups, routines, meetings, memories, rules, and notes appear here."))
                        .frame(maxWidth: .infinity).padding(.vertical, 24)
                } else {
                    VStack(spacing: 0) {
                        ForEach(Array(things.enumerated()), id: \.element.rowId) { i, thing in
                            if i > 0 { RowDivider(inset: 52) }
                            row(thing)
                        }
                    }
                    .acornGroup()
                }
            } else if loading {
                SkeletonRows(count: 3)
            }
        }
        .animation(Motion.standard, value: store.deletedThings)
        .task { await load() }
        .accessibilityIdentifier("settings.deleted.page")
    }

    private func row(_ t: DeletedThing) -> some View {
        HStack(spacing: 12) {
            if let avatar = t.avatar {
                BlobView(avatar: avatar, animated: false).frame(width: 28, height: 28).opacity(0.7)
            } else {
                SymbolTile(t.kind.symbol, tint: AcornColor.inkSecondary, ground: AcornColor.control)
            }
            VStack(alignment: .leading, spacing: 2) {
                Text(t.title).font(.acornBody.weight(.medium)).foregroundStyle(AcornColor.ink).lineLimit(2)
                Text(detail(t)).font(.acornCaption).foregroundStyle(AcornColor.inkTertiary).lineLimit(2)
            }
            Spacer(minLength: 8)
            if working.contains(t.rowId) {
                ProgressView().controlSize(.small)
            } else {
                Button("Restore") { restore(t) }.buttonStyle(.acornSecondary(small: true))
                    .accessibilityLabel("Restore \(t.title)")
                    .accessibilityIdentifier("deleted.restore.\(t.name)")
                Button { removing = t } label: { Image(systemName: "trash") }
                    .buttonStyle(.acornIcon()).help("Delete permanently").accessibilityLabel("Delete \(t.title) permanently")
                    .confirmationDialog("Delete \(removing?.title ?? String(localized: "this item")) permanently?", isPresented: $removing.holds(t),
                                        titleVisibility: .visible, presenting: removing) { thing in
                        Button("Delete Permanently", role: .destructive) { purge(thing) }
                    } message: { thing in
                        Text(thing.kind == .bot ? "Permanently removes its chats, memory, routines, and files from the server. This cannot be undone." : "This cannot be undone.")
                    }
            }
        }
        .groupRow(vertical: 9)
        .accessibilityElement(children: .contain)
    }

    private func detail(_ t: DeletedThing) -> String {
        var parts = [t.kind.label]
        if !t.detail.isEmpty { parts.append(t.detail) }
        if let end = t.purgeAt {
            let days = max(0, Int((end.timeIntervalSinceNow / 86400).rounded(.up)))
            parts.append(days <= 1 ? String(localized: "last day") : String(localized: "\(days) days left"))
        } else {
            parts.append(String(localized: "kept until you remove it"))
        }
        return parts.joined(separator: " · ")
    }

    private func load() async {
        loading = true
        defer { loading = false }
        do {
            try await store.loadDeleted()
            error = nil
        } catch {
            self.error = AcornError.from(error)
        }
    }

    private func restore(_ t: DeletedThing) {
        working.insert(t.rowId)
        note = nil
        error = nil
        Task {
            do {
                let r = try await store.restore(t.kind, id: t.id)
                Haptics.success()
                note = [String(localized: "Restored \(t.title)."), r.note].filter { !$0.isEmpty }.joined(separator: " ")
            } catch { self.error = AcornError.from(error) }
            working.remove(t.rowId)
        }
    }

    private func purge(_ t: DeletedThing) {
        working.insert(t.rowId)
        error = nil
        Task {
            do { try await store.purge(t) } catch { self.error = AcornError.from(error) }
            working.remove(t.rowId)
        }
    }
}

private extension DeletedThing {
    var rowId: String { kind.rawValue + id }
    var title: String { name.isEmpty ? kind.label : name }
}

private extension DeletedKind {
    var label: String {
        switch self {
        case .bot: String(localized: "Bot")
        case .group: String(localized: "Group")
        case .routine: String(localized: "Routine")
        case .memory: String(localized: "Memory (one)", defaultValue: "Memory")
        case .rule: String(localized: "Rule")
        case .secret: String(localized: "Secret")
        case .notification: String(localized: "Note")
        case .meeting: String(localized: "Meeting")
        case .unknown: String(localized: "Item")
        }
    }

    var symbol: String {
        switch self {
        case .bot: "bubble.left"
        case .group: "person.2.fill"
        case .routine: "clock.arrow.circlepath"
        case .memory: "books.vertical.fill"
        case .rule: "checkmark.shield"
        case .secret: "key.fill"
        case .notification: "bell.fill"
        case .meeting: "person.wave.2.fill"
        case .unknown: "trash"
        }
    }
}
