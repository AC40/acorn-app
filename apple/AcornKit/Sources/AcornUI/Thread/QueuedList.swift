import SwiftUI

enum QueueReason {
    static func text(_ status: BotStatus, name: String) -> String? {
        switch status.state {
        case .thinking, .working: String(localized: "\(name) is still working")
        case .waitingApproval where status.detail == BotStatus.asksDetail: String(localized: "\(name) needs your answer")
        case .waitingApproval: String(localized: "\(name) needs your approval")
        case .idle, .offline, .error: nil
        }
    }
}

struct QueuedList: View {
    var thread: ThreadStore
    var bot: Bot
    var editingId: String?
    var onEdit: (Item) -> Void
    @Environment(AcornStore.self) private var store
    @Environment(AppModel.self) private var app
    @State private var dropTarget: String?

    @Environment(\.threadKind) private var kind
    private var canChange: Bool { kind.isChat }

    var body: some View {
        let queued = thread.queued
        VStack(alignment: .leading, spacing: 4) {
            HStack(spacing: 6) {
                Text("Queued").acornSectionLabel()
                if let reason { Text(reason).font(.acornCaption).foregroundStyle(AcornColor.inkSecondary).lineLimit(1) }
            }
            .padding(.leading, 6)
            .accessibilityElement(children: .combine)
            ForEach(Array(queued.enumerated()), id: \.element.idKeptWhenSent) { index, item in
                row(item, index: index, count: queued.count)
                    .overlay {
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
        .animation(Motion.standard, value: queued.map(\.idKeptWhenSent))
        .animation(Motion.fade, value: dropTarget)
        .transition(.afterTheSlide)
        .accessibilityElement(children: .contain)
        .accessibilityLabel("Queued messages")
    }

    private var reason: String? { QueueReason.text(bot.status, name: kind.group.map { store.bot($0.status.botId)?.name ?? $0.name } ?? bot.name) }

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
        .steadyMenu { menuItems(item, index: index, count: count) }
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
            Button("Edit", systemImage: "pencil") { ifQueued(item, onEdit) }
            if bot.status.canSteer {
                Button("Steer", systemImage: "arrow.turn.down.right") { ifQueued(item, steer) }
            }
        }
        if count > 1, canChange {
            Divider()
            Button("Move Up", systemImage: "arrow.up") { move(item, by: -1) }.disabled(index == 0)
            Button("Move Down", systemImage: "arrow.down") { move(item, by: 1) }.disabled(index == count - 1)
        }
        if item.id != editingId {
            Divider()
            Button("Remove", systemImage: "trash", role: .destructive) { ifQueued(item, remove) }
        }
    }

    private func ifQueued(_ item: Item, _ act: (Item) -> Void) {
        if let now = thread.queued.first(where: { $0.id == item.id }) { act(now) }
    }

    private func move(_ item: Item, by step: Int) {
        let queued = thread.queued
        guard let i = queued.firstIndex(where: { $0.id == item.id }), queued.indices.contains(i + step) else { return }
        move(item.id, to: i + step)
    }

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

    private func move(_ id: String, to position: Int) {
        Haptics.selection()
        Task { do { try await thread.moveQueued(id, to: position) } catch { store.report(error) } }
    }

    private func remove(_ item: Item) {
        Task { do { try await thread.removeQueued(item.id) } catch { store.report(error) } }
    }
}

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
    var drop: (String) -> Bool
    var isTargeted: (Bool) -> Void

    func body(content: Content) -> some View {
        if isOn {
            content.dropDestination(for: String.self) { ids, _ in ids.first.map(drop) ?? false } isTargeted: { isTargeted($0) }
        } else { content }
    }
}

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
