#if os(macOS)
import AppKit
import SwiftUI

/// Every shortcut on one page (⌘/). Click a key to change it.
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
/// page (two columns) and in Settings › Shortcuts (one column).
struct ShortcutsEditor: View {
    var twoColumns: Bool
    @AppStorage(CustomShortcuts.key) private var custom = CustomShortcuts()
    /// The action whose new key is being typed.
    @State private var recording: AppAction?
    /// What the last key press did, under the action's row.
    @State private var message: (action: AppAction, text: String)?
    @State private var recorder = KeyRecorder()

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
    static let botNumbers: [(keys: String, title: String)] = [("⌘1 – ⌘9", String(localized: "Open a bot by its place in the list. Hold ⌘ to see the numbers"))]

    var body: some View {
        VStack(alignment: .leading, spacing: 20) {
            HStack(alignment: .firstTextBaseline, spacing: 12) {
                Text("Click a key to change it, then press the new keys. ⌫ removes the key, esc stops.")
                    .font(.acornCallout).foregroundStyle(AcornColor.inkSecondary)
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
            if !twoColumns { QuickMessageSettings() }
            if twoColumns {
                HStack(alignment: .top, spacing: 28) {
                    VStack(alignment: .leading, spacing: 20) { ForEach([AppMenu.app, .file, .find, .view, .go], id: \.self, content: menu) }
                    VStack(alignment: .leading, spacing: 20) {
                        ForEach([AppMenu.message, .bot, .approvals], id: \.self, content: menu)
                        fixedGroups
                    }
                }
            } else {
                ForEach(AppMenu.allCases, id: \.self, content: menu)
                fixedGroups
            }
        }
        .onDisappear { stopRecording() }
    }

    /// The shortcuts in the order of the menus.
    private func menu(_ menu: AppMenu) -> some View {
        VStack(alignment: .leading, spacing: 6) {
            group(menu.title, actions: menu.shortcuts, fixed: menu == .go ? Self.botNumbers : [])
            if menu == .approvals {
                Text("For the buttons on an approval card in a thread or the inbox.")
                    .font(.acornCaption).foregroundStyle(AcornColor.inkTertiary)
            }
        }
    }

    @ViewBuilder private var fixedGroups: some View {
        ForEach(Self.fixed(sendKey), id: \.group) { group($0.group, actions: [], fixed: $0.rows) }
    }

    private func group(_ title: String, actions: [AppAction], fixed: [(keys: String, title: String)]) -> some View {
        VStack(alignment: .leading, spacing: 0) {
            Text(title).acornSectionLabel().padding(.bottom, 6)
            VStack(spacing: 0) {
                ForEach(Array(actions.enumerated()), id: \.element) { i, action in
                    actionRow(action)
                    if i < actions.count - 1 || !fixed.isEmpty { Divider().padding(.leading, 12) }
                }
                ForEach(Array(fixed.enumerated()), id: \.offset) { i, row in
                    HStack(spacing: 10) {
                        Text(row.title).font(.acornBody).foregroundStyle(AcornColor.ink)
                        Spacer(minLength: 8)
                        KeyCap(row.keys, prominent: true)
                    }
                    .padding(.horizontal, 12).padding(.vertical, 7)
                    if i < fixed.count - 1 { Divider().padding(.leading, 12) }
                }
            }
            .acornSurface(radius: Radius.m)
        }
        .frame(maxWidth: .infinity, alignment: .leading)
    }

    private func actionRow(_ action: AppAction) -> some View {
        let isRecording = recording == action
        let combo = custom.combo(for: action)
        return VStack(alignment: .leading, spacing: 3) {
            HStack(spacing: 8) {
                Text(action.title.replacingOccurrences(of: "…", with: "")).font(.acornBody).foregroundStyle(AcornColor.ink)
                Spacer(minLength: 8)
                if custom.isCustom(action) && !isRecording {
                    Button { set(nil, reset: true, for: action) } label: {
                        Image(systemName: "arrow.uturn.backward").font(.system(size: 10, weight: .semibold))
                    }
                    .buttonStyle(.plain).foregroundStyle(AcornColor.inkTertiary)
                    .help("Back to \(action.defaultCombo.display)")
                    .accessibilityLabel("Restore the default key")
                }
                Button { isRecording ? stopRecording() : startRecording(action) } label: {
                    if isRecording {
                        Text("Type keys…")
                            .font(.system(size: 11.5, weight: .medium, design: .rounded))
                            .foregroundStyle(AcornColor.accent)
                            .padding(.horizontal, 6).padding(.vertical, 1.5)
                            .acornSurface(AcornColor.accentSoft, radius: Radius.xs, stroke: AcornColor.accent.opacity(0.5))
                    } else if let combo {
                        KeyCap(combo.display, prominent: true)
                    } else {
                        Text("No key").font(.acornCaption).foregroundStyle(AcornColor.inkTertiary)
                            .padding(.horizontal, 6).padding(.vertical, 1.5)
                            .acornOutline(radius: Radius.xs, dash: [3, 2])
                    }
                }
                .buttonStyle(.plain)
                .help(isRecording ? "Press the new keys" : "Change the key")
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
            Button("Change Key") { startRecording(action) }
            Button("Remove Key") { set(nil, for: action) }.disabled(combo == nil)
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
            message = (action, String(localized: "Taken from “\(lost.title.replacingOccurrences(of: "…", with: ""))”, which now has no key."))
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
