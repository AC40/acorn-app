import SwiftUI

/// Messages waiting for the current turn to finish, in the order they run.
/// Each can be changed, steered into the running turn, sent now (which
/// stops the turn), moved (drag, or the menu) or removed.
struct QueuedList: View {
    var thread: ThreadStore
    var bot: Bot
    /// The message being changed in the field.
    var editingId: String?
    var onEdit: (Item) -> Void
    @Environment(AcornStore.self) private var store
    @Environment(AppModel.self) private var app
    /// The row a dragged message would land on.
    @State private var dropTarget: String?

    @Environment(\.threadKind) private var kind
    /// Elsewhere a message can only be taken out of the queue.
    private var canChange: Bool { kind.isChat }

    var body: some View {
        let queued = thread.queued
        VStack(alignment: .leading, spacing: 4) {
            Text("Queued").acornSectionLabel().padding(.leading, 6)
            ForEach(Array(queued.enumerated()), id: \.element.id) { index, item in
                row(item, index: index, count: queued.count)
                    .overlay {
                        // A dragged message dropped here takes this row's place.
                        if dropTarget == item.id {
                            Color.clear.acornOutline(radius: Radius.m, stroke: AcornColor.accent, lineWidth: 1.5)
                                .transition(.opacity)
                        }
                    }
                    .modifier(DropPlace(isOn: canChange) { id in
                        guard id != item.id, queued.contains(where: { $0.id == id }) else { return false }
                        move(id, to: index)
                        return true
                    } isTargeted: { on in
                        if on { dropTarget = item.id } else if dropTarget == item.id { dropTarget = nil }
                    })
                    .transition(.opacity)
            }
        }
        .animation(Motion.standard, value: queued.map(\.id))
        .animation(Motion.fade, value: dropTarget)
        // Added by Return: no movement (`.move(edge: .bottom)` slid it its
        // whole height up over the message field).
        .transition(.opacity)
        .accessibilityElement(children: .contain)
        .accessibilityLabel("Queued messages")
    }

    private func row(_ item: Item, index: Int, count: Int) -> some View {
        let editing = item.id == editingId
        return HStack(spacing: 6) {
            if canChange {
                Image(systemName: "line.3.horizontal")
                    .font(.system(size: 10, weight: .semibold))
                    .foregroundStyle(AcornColor.inkTertiary)
                    .frame(width: textScaled(14))
                    .help("Drag to change the order")
                    .accessibilityHidden(true)
            }
            Text(summary(item))
                .font(.acornCallout)
                .foregroundStyle(editing ? AcornColor.accent : AcornColor.inkSecondary)
                .lineLimit(1)
                .frame(maxWidth: .infinity, alignment: .leading)
            if editing {
                Text("Editing").font(.acornMicro).foregroundStyle(AcornColor.accent)
            } else {
                actions(item, index: index, count: count)
            }
        }
        .padding(.leading, 8).padding(.trailing, 4).padding(.vertical, 3)
        .frame(minHeight: textScaled(28))
        .background(AcornColor.sunken.opacity(0.7), in: RoundedRectangle(cornerRadius: Radius.m, style: .continuous))
        .contentShape(RoundedRectangle(cornerRadius: Radius.m, style: .continuous))
        .modifier(Drags(isOn: canChange, id: item.id, text: summary(item)))
        .contextMenu { menuItems(item, index: index, count: count) }
        .accessibilityElement(children: .combine)
        .accessibilityLabel("Queued: \(summary(item))")
        .accessibilityActions { menuItems(item, index: index, count: count) }
    }

    @ViewBuilder private func actions(_ item: Item, index: Int, count: Int) -> some View {
        #if os(macOS)
        HStack(spacing: 0) {
            if canChange {
                if bot.status.canSteer {
                    iconButton("arrow.turn.down.right", help: AppAction.steerQueued.hint(String(localized: "Steer: give it to \(bot.name) now, without stopping")),
                               label: String(localized: "Steer")) { steer(item) }
                }
                iconButton("forward.end.fill", help: String(localized: "Send now: stop the current turn and run this next"), label: String(localized: "Send now")) { sendNow(item) }
                iconButton("pencil", help: String(localized: "Edit (↑ in the empty message field)"), label: String(localized: "Edit")) { onEdit(item) }
            }
            iconButton("xmark", help: String(localized: "Remove"), label: String(localized: "Remove")) { remove(item) }
        }
        #else
        HStack(spacing: 2) {
            if canChange && bot.status.canSteer {
                iconButton("arrow.turn.down.right", help: String(localized: "Steer"), label: String(localized: "Steer")) { steer(item) }
            }
            Menu {
                menuItems(item, index: index, count: count)
            } label: {
                Image(systemName: "ellipsis").font(.system(size: 13, weight: .semibold))
                    .foregroundStyle(AcornColor.inkSecondary)
                    .frame(width: 32, height: 28).contentShape(Rectangle())
            }
            .menuIndicator(.hidden)
            .accessibilityLabel("More for this queued message")
        }
        #endif
    }

    private func iconButton(_ symbol: String, help: String, label: String, action: @escaping () -> Void) -> some View {
        Button(action: action) {
            Image(systemName: symbol).font(.system(size: 10, weight: .bold))
        }
        #if os(macOS)
        .buttonStyle(.acornIcon(size: 22))
        #else
        .buttonStyle(.acornIcon(size: 28))
        #endif
        .help(help)
        .accessibilityLabel(label)
    }

    @ViewBuilder private func menuItems(_ item: Item, index: Int, count: Int) -> some View {
        if item.id != editingId, canChange {
            Button("Edit", systemImage: "pencil") { onEdit(item) }
            if bot.status.canSteer {
                Button("Steer", systemImage: "arrow.turn.down.right") { steer(item) }
            }
            Button("Send Now", systemImage: "forward.end.fill") { sendNow(item) }
        }
        if count > 1, canChange {
            Divider()
            Button("Move Up", systemImage: "arrow.up") { move(item.id, to: index - 1) }.disabled(index == 0)
            Button("Move Down", systemImage: "arrow.down") { move(item.id, to: index + 1) }.disabled(index == count - 1)
        }
        if item.id != editingId {
            Divider()
            Button("Remove", systemImage: "trash", role: .destructive) { remove(item) }
        }
    }

    /// The text, or what is attached when there is none.
    private func summary(_ item: Item) -> String {
        if let t = item.text?.trimmingCharacters(in: .whitespacesAndNewlines), !t.isEmpty {
            return t.replacingOccurrences(of: "\n", with: " ")
        }
        if case .userMessage(let d) = item.payload, let first = d.attachments.first {
            return String(localized: "Attachment: \(first.name)")
        }
        return String(localized: "Message")
    }

    private func steer(_ item: Item) {
        Haptics.tap()
        Task {
            do {
                if try await thread.steerQueued(item.id) == false {
                    app.notice = .init(text: String(localized: "The turn had ended. It runs next"), symbol: "text.append")
                }
            } catch { store.report(error) }
        }
    }

    private func sendNow(_ item: Item) {
        Haptics.tap()
        Task { do { try await thread.sendQueuedNow(item.id) } catch { store.report(error) } }
    }

    private func move(_ id: String, to position: Int) {
        Haptics.selection()
        Task { do { try await thread.moveQueued(id, to: position) } catch { store.report(error) } }
    }

    private func remove(_ item: Item) {
        Task { do { try await thread.removeQueued(item.id) } catch { store.report(error) } }
    }
}

/// A queued message that can be picked up. Where the order is fixed it cannot.
private struct Drags: ViewModifier {
    var isOn: Bool
    var id: String
    var text: String

    func body(content: Content) -> some View {
        if isOn {
            content.draggable(id) {
                Text(text).font(.acornCallout).lineLimit(1).padding(.horizontal, 10).padding(.vertical, 6)
                    .acornSurface(AcornColor.raised, radius: Radius.m)
            }
        } else { content }
    }
}

private struct DropPlace: ViewModifier {
    var isOn: Bool
    /// Takes the message with this id; false: it does not belong here.
    var drop: (String) -> Bool
    var isTargeted: (Bool) -> Void

    func body(content: Content) -> some View {
        if isOn {
            content.dropDestination(for: String.self) { ids, _ in ids.first.map(drop) ?? false } isTargeted: { isTargeted($0) }
        } else { content }
    }
}

/// Above the field while a queued message is being changed.
struct EditQueuedBar: View {
    var item: Item
    var onClose: () -> Void

    var body: some View {
        HStack(spacing: 8) {
            RoundedRectangle(cornerRadius: 1.5).fill(AcornColor.accent).frame(width: 3, height: 28)
            VStack(alignment: .leading, spacing: 1) {
                Text("Edit queued message").font(.acornCaption.weight(.semibold)).foregroundStyle(AcornColor.accent)
                Text((item.text ?? "").replacingOccurrences(of: "\n", with: " "))
                    .font(.acornCaption).foregroundStyle(AcornColor.inkSecondary).lineLimit(1)
            }
            .frame(maxWidth: .infinity, alignment: .leading)
            Button(action: onClose) { Image(systemName: "xmark") }
                .buttonStyle(.acornIcon(size: 22))
                .help("Don't change it (esc)")
                .accessibilityLabel("Cancel the edit")
        }
        .padding(.horizontal, 10).padding(.vertical, 6)
        .accessibilityIdentifier("edit-queued-bar")
    }
}
