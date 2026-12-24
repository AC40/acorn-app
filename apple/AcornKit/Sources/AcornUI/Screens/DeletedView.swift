import SwiftUI

/// Settings › Deleted: what can still come back, newest first.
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
            Text("Deleted things stay here for 30 days. A bot comes back with its chat, routines, memory and files.")
                .font(.acornCallout).foregroundStyle(AcornColor.inkSecondary).fixedSize(horizontal: false, vertical: true)
            if let note {
                Label(note, systemImage: "checkmark.circle.fill").font(.acornCallout).foregroundStyle(AcornColor.moss)
                    .fixedSize(horizontal: false, vertical: true)
            }
            if let error {
                ErrorMessageView(error)
                if store.deletedThings == nil { Button("Try Again") { Task { await load() } }.buttonStyle(.acornSecondary(small: true)) }
            }
            if let things = store.deletedThings {
                if things.isEmpty {
                    EmptyStateView(symbol: "trash", title: "Nothing deleted", message: "Bots, groups, routines, meetings, memories, rules and notes you delete show here.")
                        .frame(maxWidth: .infinity).padding(.vertical, 24)
                } else {
                    VStack(spacing: 0) {
                        ForEach(Array(things.enumerated()), id: \.element.rowId) { i, thing in
                            if i > 0 { RowDivider(inset: 52) }
                            row(thing)
                        }
                    }
                    .acornSurface()
                }
            } else if loading {
                SkeletonRows(count: 3)
            }
        }
        .animation(Motion.gentle(Motion.standard), value: store.deletedThings)
        .task { await load() }
        .confirmationDialog("Delete \(removing?.title ?? "it") for good?", isPresented: Binding(get: { removing != nil }, set: { if !$0 { removing = nil } }),
                            titleVisibility: .visible, presenting: removing) { thing in
            Button("Delete for Good", role: .destructive) { purge(thing) }
        } message: { thing in
            Text(thing.kind == .bot ? "Its chat, memory, routines and files are removed from the server. This cannot be undone." : "This cannot be undone.")
        }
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
                    .buttonStyle(.acornIcon()).help("Delete for good").accessibilityLabel("Delete \(t.title) for good")
            }
        }
        .padding(.horizontal, 12).padding(.vertical, 9)
        .accessibilityElement(children: .contain)
    }

    private func detail(_ t: DeletedThing) -> String {
        var parts = [t.kind.label]
        if !t.detail.isEmpty { parts.append(t.detail) }
        if let end = t.purgeAt {
            let days = max(0, Int((end.timeIntervalSinceNow / 86400).rounded(.up)))
            parts.append(days <= 1 ? "last day" : "\(days) days left")
        } else {
            parts.append("kept until you remove it")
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
            let e = AcornError.from(error)
            self.error = e.status == 404 ? AcornError(code: "old_server", message: "This server cannot bring deleted things back.", hint: "Update the Acorn server.") : e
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
                note = ["\(t.title) is back.", r.note].filter { !$0.isEmpty }.joined(separator: " ")
            } catch { self.error = AcornError.from(error) }
            working.remove(t.rowId)
        }
    }

    private func purge(_ t: DeletedThing) {
        working.insert(t.rowId)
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
        case .bot: "Bot"
        case .group: "Group"
        case .routine: "Routine"
        case .memory: "Memory"
        case .rule: "Rule"
        case .secret: "Secret"
        case .notification: "Note"
        case .meeting: "Meeting"
        case .unknown: "Item"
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
