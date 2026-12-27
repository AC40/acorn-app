#if os(macOS)
import AppKit
import SwiftUI

/// Every shortcut on one page (⌘/). Click a shortcut to change it.
struct ShortcutsSheet: View {
    @Environment(\.dismiss) private var dismiss

    var body: some View {
        SheetScaffold(String(localized: "Keyboard Shortcuts"), size: CGSize(width: 760, height: 660), cancelTitle: nil, confirm: SheetConfirm(String(localized: "Done")) { dismiss() }) {
            ScrollView { ShortcutsEditor(twoColumns: true).padding(24) }
        }
        .accessibilityIdentifier("shortcuts.sheet")
    }
}

/// The list of shortcuts, where a click on a key changes it. On the ⌘/
/// page (two columns) and in Settings › Shortcuts (one column, with a search
/// and a choice of the group in the toolbar).
struct ShortcutsEditor: View {
    var twoColumns: Bool
    @AppStorage(CustomShortcuts.key) private var custom = CustomShortcuts()
    /// The action whose new key is being typed.
    @State private var recording: AppAction?
    /// What the last key press did, under the action's row.
    @State private var message: (action: AppAction, text: String)?
    @State private var recorder = KeyRecorder()
    @State private var query = ""
    /// The title of the only group to show.
    @State private var onlyGroup: String?

    /// Shortcuts that are not in the action list: they belong to a field or
    /// a picker. They cannot be changed.
    static func fixed(_ send: SendKey) -> [(group: String, rows: [(keys: String, title: String)])] {
        [
            (String(localized: "Message"), [(send.keys, String(localized: "Send")), (send.newLineKeys, String(localized: "New line")), ("⇥", String(localized: "Use the suggested message")), (String(localized: "esc esc"), String(localized: "Stop the bot")),
                         ("A–Z", String(localized: "Start a message from anywhere in a thread"))]),
            (String(localized: "Brain picker"), [("↑ ↓", String(localized: "Move through the models")), ("↩", String(localized: "Choose")), ("← →", String(localized: "Change the effort"))]),
            (String(localized: "Files"), [("⌘ click", String(localized: "Select a file")), ("⇧ click", String(localized: "Select up to here")), ("⌘A", String(localized: "Select all")), ("↩", String(localized: "Rename the selected file")),
                       ("⌃⌘N", String(localized: "New folder")), ("⌘⌫", String(localized: "Delete the selected files"))]),
        ]
    }
    @AppStorage(SendKey.storageKey) private var sendKey: SendKey = .return
    static let botNumbers: [(keys: String, title: String)] = [("⌘1 – ⌘9", String(localized: "Open bot by sidebar position (hold ⌘ to preview)"))]

    private struct Group: Identifiable {
        var title: String
        var actions: [AppAction] = []
        var fixed: [(keys: String, title: String)] = []
        var id: String { title }
    }

    /// The shortcuts in the order of the menus, then the ones of fields and pickers.
    private var groups: [Group] {
        let fixed = Self.fixed(sendKey), titles = AppMenu.allCases.map(\.title)
        return AppMenu.allCases.map { m in
            Group(title: m.title, actions: m.shortcuts, fixed: (m == .go ? Self.botNumbers : []) + fixed.filter { $0.group == m.title }.flatMap(\.rows))
        } + fixed.filter { !titles.contains($0.group) }.map { Group(title: $0.group, fixed: $0.rows) }
    }

    /// What the search and the choice of a group leave. The keys count too: "⌘K".
    private var shown: [Group] {
        let q = query.trimmingCharacters(in: .whitespaces)
        return groups.filter { onlyGroup == nil || $0.title == onlyGroup }.compactMap { g in
            guard !q.isEmpty else { return g }
            var g = g
            g.actions = g.actions.filter { $0.plainTitle.localizedStandardContains(q) || custom.combo(for: $0)?.display.localizedStandardContains(q) == true }
            g.fixed = g.fixed.filter { $0.title.localizedStandardContains(q) || $0.keys.localizedStandardContains(q) }
            return g.actions.isEmpty && g.fixed.isEmpty ? nil : g
        }
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 20) {
            HStack(alignment: .firstTextBaseline, spacing: 12) {
                Text("Click a shortcut to change it. Press ⌫ to remove it.")
                    .font(.acornCallout).foregroundStyle(AcornColor.inkSecondary).padding(.leading, PageMetrics.rowInset)
                    .fixedSize(horizontal: false, vertical: true)
                Spacer(minLength: 0)
                if !custom.isEmpty {
                    Button("Restore Defaults") {
                        stopRecording()
                        custom = CustomShortcuts()
                        message = nil
                    }
                    .buttonStyle(.acornSecondary(small: true))
                    .accessibilityIdentifier("shortcuts.restore")
                }
            }
            if twoColumns {
                let half = AppMenu.allCases.count { [.app, .file, .find, .view, .go].contains($0) }
                HStack(alignment: .top, spacing: 28) {
                    VStack(alignment: .leading, spacing: 20) { ForEach(groups.prefix(half), content: group) }
                    VStack(alignment: .leading, spacing: 20) { ForEach(groups.dropFirst(half), content: group) }
                }
            } else {
                if shown.isEmpty { Text("No results").font(.acornCallout).foregroundStyle(AcornColor.inkSecondary) }
                ForEach(shown, content: group)
            }
        }
        .modifier(Filters(isOn: !twoColumns, query: $query, group: $onlyGroup, groups: groups.map(\.title)))
        .onDisappear { stopRecording() }
    }

    private struct Filters: ViewModifier {
        var isOn: Bool
        @Binding var query: String
        @Binding var group: String?
        var groups: [String]

        func body(content: Content) -> some View {
            if isOn {
                content
                    .searchable(text: $query, placement: .toolbar, prompt: Text("Search shortcuts"))
                    .toolbar {
                        ToolbarItem(placement: .primaryAction) {
                            Picker("Category", selection: $group) {
                                Text("All Categories").tag(String?.none)
                                Divider()
                                ForEach(groups, id: \.self) { Text($0).tag(String?.some($0)) }
                            }
                            .pickerStyle(.menu)
                            .accessibilityIdentifier("shortcuts.category")
                        }
                    }
            } else { content }
        }
    }

    private func group(_ g: Group) -> some View {
        SettingsGroup(g.title) {
            ForEach(Array(g.actions.enumerated()), id: \.element) { i, action in
                if i > 0 { RowDivider() }
                actionRow(action).settingsMark(action.plainTitle)
            }
            ForEach(Array(g.fixed.enumerated()), id: \.offset) { i, row in
                if i > 0 || !g.actions.isEmpty { RowDivider() }
                HStack(spacing: 10) {
                    Text(row.title).font(.acornBody).foregroundStyle(AcornColor.ink)
                    Spacer(minLength: 8)
                    KeyCap(row.keys, prominent: true)
                }
                .padding(.horizontal, 12).padding(.vertical, 7)
            }
        }
    }

    private func actionRow(_ action: AppAction) -> some View {
        let isRecording = recording == action
        let combo = custom.combo(for: action)
        return VStack(alignment: .leading, spacing: 3) {
            HStack(spacing: 8) {
                Text(action.plainTitle).font(.acornBody).foregroundStyle(AcornColor.ink)
                Spacer(minLength: 8)
                if custom.isCustom(action) && !isRecording {
                    Button { set(nil, reset: true, for: action) } label: {
                        Image(systemName: "arrow.uturn.backward").font(.system(size: 10, weight: .semibold))
                    }
                    .buttonStyle(.plain).foregroundStyle(AcornColor.inkTertiary)
                    .help("Reset to \(action.defaultCombo.display)")
                    .accessibilityLabel("Reset to default")
                }
                Button { isRecording ? stopRecording() : startRecording(action) } label: {
                    if isRecording {
                        Text("Press keys…")
                            .font(.system(size: 11.5, weight: .medium, design: .rounded))
                            .foregroundStyle(AcornColor.accent)
                            .padding(.horizontal, 6).padding(.vertical, 1.5)
                            .acornSurface(AcornColor.accentSoft, radius: Radius.xs, stroke: AcornColor.accent.opacity(0.5))
                    } else if let combo {
                        KeyCap(combo.display, prominent: true)
                    } else {
                        Text("None").font(.acornCaption).foregroundStyle(AcornColor.inkTertiary)
                            .padding(.horizontal, 6).padding(.vertical, 1.5)
                            .acornOutline(radius: Radius.xs, dash: [3, 2])
                    }
                }
                .buttonStyle(.plain)
                .help(isRecording ? "Press new shortcut" : "Change shortcut")
                .accessibilityIdentifier("shortcut.\(action.rawValue)")
            }
            if let message, message.action == action {
                Text(message.text).font(.acornCaption).foregroundStyle(AcornColor.inkSecondary)
                    .fixedSize(horizontal: false, vertical: true)
            }
        }
        .padding(.horizontal, 12).padding(.vertical, 7)
        .background(isRecording ? AcornColor.accentSoft.opacity(0.5) : .clear)
        .contextMenu {
            Button("Change Shortcut") { startRecording(action) }
            Button("Clear Shortcut") { set(nil, for: action) }.disabled(combo == nil)
            Button("Restore Default (\(action.defaultCombo.display))") { set(nil, reset: true, for: action) }.disabled(!custom.isCustom(action))
        }
    }

    private func startRecording(_ action: AppAction) {
        recording = action
        message = nil
        recorder.start { event in
            switch event {
            case .cancel: stopRecording()
            case .remove: set(nil, for: action); stopRecording()
            case .combo(let combo):
                if let problem = CustomShortcuts.problem(with: combo) {
                    message = (action, problem)   // keep listening for a better key
                } else {
                    set(combo, for: action)
                    stopRecording()
                }
            }
        }
    }

    private func stopRecording() {
        recorder.stop()
        recording = nil
    }

    /// Saves a key (or no key, or the default) and says which action lost it.
    private func set(_ combo: KeyCombo?, reset: Bool = false, for action: AppAction) {
        var next = custom
        let lost = reset ? next.reset(action) : next.set(combo, for: action)
        custom = next
        if let lost {
            message = (action, String(localized: "Taken from “\(lost.plainTitle)”, which now has no key."))
        } else if message?.action == action {
            message = nil
        }
    }
}

/// Listens for the next key press while a shortcut is being changed. The key
/// goes nowhere else: not to the menus, not to the sheet's buttons.
@MainActor
final class KeyRecorder {
    enum Press { case combo(KeyCombo), remove, cancel }
    private var monitor: Any?
    /// The place of the last key on the keyboard.
    private(set) var keyCode: UInt16 = 0

    func start(_ handler: @escaping @MainActor (Press) -> Void) {
        stop()
        monitor = NSEvent.addLocalMonitorForEvents(matching: .keyDown) { [weak self] event in
            MainActor.assumeIsolated {
                self?.keyCode = event.keyCode
                handler(Self.press(event))
            }
            return nil
        }
    }

    func stop() {
        if let monitor { NSEvent.removeMonitor(monitor) }
        monitor = nil
    }

    static func press(_ event: NSEvent) -> Press {
        let flags = event.modifierFlags.intersection([.command, .shift, .option, .control])
        if flags.isEmpty, event.keyCode == 53 { return .cancel }                      // esc
        if flags.isEmpty, event.keyCode == 51 || event.keyCode == 117 { return .remove } // ⌫ and ⌦
        if let combo = MacShortcuts.combo(keyCode: event.keyCode, characters: event.charactersIgnoringModifiers, flags: flags) {
            return .combo(combo)
        }
        // No ⌘ or ⌃: give it back as a combination so the sheet can say why it cannot be used.
        return .combo(KeyCombo((event.charactersIgnoringModifiers ?? "").lowercased(), []))
    }
}
#endif
