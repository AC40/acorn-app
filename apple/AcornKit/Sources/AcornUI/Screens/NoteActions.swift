import SwiftUI

// What can be done with an entry of the inbox besides reading and answering
// it. The cards themselves are in `InboxView`.

/// Mark as unread, snooze and delete, at the end of a card's menu. An entry
/// can stand for several runs of a routine: they go together.
struct NoteMenuItems: View {
    var notes: [AcornNotification]
    @Environment(AppModel.self) private var app
    @Environment(AcornStore.self) private var store

    var body: some View {
        if store.supportsChatList {
            if let newest = notes.first, notes.allSatisfy(\.read) {
                // The newest only: one entry, one thing to come back to.
                Button("Mark as Unread", systemImage: "envelope.badge") { app.run { try await $0.markNotificationsUnread([newest.id]) } }
            }
            Divider()
            SnoozeMenu(target: SnoozeTarget(notes: notes.map(\.id)), until: notes.compactMap(\.snoozedUntil).filter { $0 > Date() }.max())
            Button("Delete", systemImage: "trash", role: .destructive) { app.requestDelete(.notes(notes)) }
        }
    }
}

/// The notes that come back later, folded at the end of the inbox.
struct SnoozedNotes: View {
    @Binding var replies: [String: String]
    @Environment(AcornStore.self) private var store
    @State private var open = false

    var body: some View {
        let stacks = Self.stacks(store.snoozedNotes)
        if !stacks.isEmpty {
            VStack(alignment: .leading, spacing: 8) {
                Button { Motion.toggle(opening: !open) { open.toggle() } } label: {
                    HStack(spacing: 5) {
                        Text("Snoozed (\(stacks.count))").acornSectionLabel()
                        Image(systemName: "chevron.right").font(.system(size: 8, weight: .bold)).foregroundStyle(AcornColor.inkTertiary)
                            .rotationEffect(.degrees(open ? 90 : 0))
                    }
                    .contentShape(Rectangle())
                }
                .buttonStyle(.plain)
                .padding(.horizontal, Space.xs)
                .accessibilityLabel("Snoozed, \(stacks.count), \(open ? "open" : "folded")")
                .accessibilityIdentifier("inbox.snoozed")
                if open {
                    VStack(spacing: 0) {
                        ForEach(stacks) { stack in
                            if stack.id != stacks.first?.id { RowDivider(inset: NoteCard.textInset) }
                            NoteCard(stack: stack, isNew: false, replies: $replies)
                        }
                    }
                    .acornSurface()
                    .transition(.reveal)
                }
            }
        }
    }

    static func stacks(_ notes: [AcornNotification]) -> [InboxStack] {
        let digest = InboxDigest(notes)
        return digest.new + digest.earlier.flatMap(\.stacks)
    }
}
