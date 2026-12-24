#if os(macOS)
import SwiftUI

/// The field of the quick message, and under it what came of it.
struct QuickMessageView: View {
    var message: QuickMessage
    var close: () -> Void
    /// The content has another shape: the window's shadow follows it.
    var reshaped: () -> Void
    @Environment(AppModel.self) private var app
    @AppStorage("appearance") private var appearance: AppearanceMode = .system

    var body: some View {
        VStack(spacing: 0) {
            Group {
                if let lock = app.system?.lock, lock.isLocked {
                    AppLockScreen(lock: lock, isSmall: true).frame(height: 180)
                } else if let store = app.store, !app.isOnboarding {
                    QuickMessageBody(message: message, close: close).environment(store)
                } else {
                    HStack(spacing: 10) {
                        AcornMark().frame(width: 22, height: 22)
                        Text("Connect Acorn to your server first.").font(.acornBody).foregroundStyle(AcornColor.inkSecondary)
                        Spacer()
                        Button("Open Acorn") { close(); QuickMessageBody.showAcorn(app) }.buttonStyle(.acornPrimary(small: true))
                    }
                    .padding(16)
                }
            }
            .acornClipped(radius: Radius.xl, stroke: .clear)
            .acornSurface(AcornColor.raised, radius: Radius.xl, stroke: AcornColor.hairlineStrong)
            .onGeometryChange(for: CGSize.self) { $0.size } action: { _ in reshaped() }
            Spacer(minLength: 0)
        }
        .onExitCommand(perform: close)
        .onChange(of: app.system?.lock.isAsking == true) { _, asks in if !asks { QuickMessageCenter.shared.takeKeys() } }
        .acornThemed()
        .preferredColorScheme(appearance.colorScheme)
    }
}

struct QuickMessageBody: View {
    @Bindable var message: QuickMessage
    var close: () -> Void
    @Environment(AppModel.self) private var app
    @Environment(AcornStore.self) private var store
    @FocusState private var focused: Bool
    @State private var answerHeight: CGFloat = 0

    private var phase: QuickMessage.Phase { message.phase(in: store) }

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            field
            if let error = message.error {
                RowDivider(inset: 0)
                ErrorMessageView(error).padding(14)
            }
            if message.sent != nil || message.isSending {
                RowDivider(inset: 0)
                outcome
            }
            RowDivider(inset: 0)
            footer
        }
        .onAppear {
            focused = true
            // It comes back after an unlock with the answer already there.
            if QuickMessageCenter.shared.visibleBotId != nil { message.markSeen(in: store) }
        }
        .onReceive(NotificationCenter.default.publisher(for: NSWindow.didBecomeKeyNotification)) { note in
            if note.object is QuickPanel { focused = true; message.markSeen(in: store) }
        }
        .onChange(of: phase) { _, now in
            if now == .answered, QuickMessageCenter.shared.visibleBotId != nil { message.markSeen(in: store) }
        }
    }

    // MARK: Field

    private var field: some View {
        HStack(alignment: .top, spacing: 12) {
            botMenu
            TextField("Message \(message.bot(in: store)?.name ?? "a bot")…", text: $message.text, axis: .vertical)
                .textFieldStyle(.plain)
                .font(.system(size: 16))
                .foregroundStyle(AcornColor.ink)
                .lineLimit(1...6)
                .focused($focused)
                .padding(.top, textScaled(5))
                .onSubmit { message.send(store) }
                .onKeyPress(.tab, phases: .down) { press in
                    message.step(press.modifiers.contains(.shift) ? -1 : 1, in: store)
                    return .handled
                }
                .accessibilityIdentifier("quick.text")
            Button { message.send(store) } label: {
                Image(systemName: "arrow.up").font(.system(size: 13, weight: .bold))
                    .foregroundStyle(AcornColor.onAccent)
                    .frame(width: textScaled(28), height: textScaled(28))
                    .background(AcornColor.accent, in: Circle())
                    .opacity(canSend ? 1 : 0.35)
            }
            .buttonStyle(.plain)
            .disabled(!canSend)
            .help("Send (↩)")
            .accessibilityLabel("Send")
        }
        .padding(14)
    }

    private var canSend: Bool { !message.isSending && !message.text.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty && !store.bots.isEmpty }

    private var botMenu: some View {
        Menu {
            ForEach(store.bots) { b in
                Button { message.choose(b.id) } label: { Text(b.name) }
            }
        } label: {
            HStack(spacing: 6) {
                if let bot = message.bot(in: store) {
                    BlobView(avatar: bot.avatar, animated: false).frame(width: textScaled(26), height: textScaled(26))
                    Text(bot.name).font(.acornBody.weight(.semibold)).foregroundStyle(AcornColor.ink).lineLimit(1)
                } else {
                    Text("No bots").font(.acornBody).foregroundStyle(AcornColor.inkSecondary)
                }
                PopUpChevron()
            }
            .frame(maxWidth: 180, minHeight: textScaled(28), alignment: .leading)
            .contentShape(Rectangle())
        }
        .menuStyle(.button).buttonStyle(.plain).menuIndicator(.hidden).fixedSize()
        .help("Choose the bot (⇥)")
        .accessibilityLabel("Bot")
        .accessibilityValue(message.bot(in: store)?.name ?? "None")
    }

    // MARK: What came of it

    private var outcome: some View {
        let answers = message.answers(in: store)
        let approvals = message.approvals(in: store)
        return ScrollView {
            VStack(alignment: .leading, spacing: 12) {
                if let text = message.sent?.text {
                    Text(text).font(.acornCallout).foregroundStyle(AcornColor.inkSecondary).lineLimit(2)
                        .accessibilityLabel("You wrote: \(text)")
                }
                ForEach(answers) { item in
                    if case .error(let data) = item.payload {
                        ErrorMessageView(AcornError(code: data.code ?? "error", message: item.text ?? "Something went wrong.", hint: data.hint))
                    } else {
                        MarkdownView(item.text ?? "", font: .acornBody)
                    }
                }
                if !approvals.isEmpty { ApprovalList(approvals: approvals) }
                status
            }
            .padding(.horizontal, 16).padding(.vertical, 12)
            .frame(maxWidth: .infinity, alignment: .leading)
            .onGeometryChange(for: CGFloat.self) { $0.size.height } action: { answerHeight = $0 }
        }
        .defaultScrollAnchor(.top)
        .frame(height: min(max(answerHeight, 44), 400))
    }

    @ViewBuilder private var status: some View {
        let bot = store.bot(message.sentBotId ?? message.botId)
        let name = bot?.name ?? "The bot"
        switch phase {
        case .writing, .answered: EmptyView()
        case .sending: working("Sending")
        case .waiting: working("\(name) finishes something else first")
        case .working:
            if bot?.status.state == .waitingApproval {
                if message.approvals(in: store).isEmpty {
                    Text("\(name) asks you something. Open the chat to answer.").font(.acornCallout).foregroundStyle(AcornColor.ink)
                }
            } else {
                working(bot?.status.detail.flatMap { $0.isEmpty ? nil : $0 } ?? "\(name) is working")
            }
        case .stopped: Text("\(name) stopped without an answer. The chat shows what it did.").font(.acornCallout).foregroundStyle(AcornColor.inkSecondary)
        }
    }

    private func working(_ text: String) -> some View {
        HStack(spacing: 8) {
            ProgressView().controlSize(.small)
            Text(text).font(.acornCallout).foregroundStyle(AcornColor.inkSecondary).lineLimit(1)
        }
        .accessibilityElement(children: .combine)
    }

    // MARK: Footer

    private var footer: some View {
        HStack(spacing: 14) {
            hint("↩", "Send")
            hint("⇥", "Next bot")
            hint("esc", "Close")
            Spacer(minLength: 8)
            if message.sent != nil {
                if phase == .answered {
                    Button("Copy") {
                        Clipboard.copy(message.answers(in: store).compactMap(\.text).joined(separator: "\n\n"))
                    }
                    .keyboardShortcut("c", modifiers: [.command, .shift])
                    .help("Copy the answer (⇧⌘C)")
                }
                Button("Open in Chat") { openChat() }
                    .keyboardShortcut("o")
                    .help("Open in Chat (⌘O)")
            }
        }
        .buttonStyle(.acornSecondary(small: true))
        .padding(.horizontal, 14).padding(.vertical, 8)
        .frame(minHeight: textScaled(42))
        .background(AcornColor.sunken.opacity(0.5))
    }

    private func hint(_ key: String, _ text: String) -> some View {
        HStack(spacing: 5) {
            KeyCap(key, prominent: true)
            Text(text).font(.acornCaption).foregroundStyle(AcornColor.inkSecondary)
        }
        .lineLimit(1).fixedSize()
        .accessibilityHidden(true)
    }

    private func openChat() {
        guard let id = message.sentBotId ?? message.bot(in: store)?.id else { return }
        close()
        message.clear()
        Self.showAcorn(app)
        app.open(bot: id)
    }

    static func showAcorn(_ app: AppModel) {
        NSApp.activate()
        app.showMainWindow?()
    }
}

/// Settings › Shortcuts: the key that works in every app.
struct QuickMessageSettings: View {
    private var key: QuickKey { QuickMessageCenter.shared.key }
    @Environment(AppModel.self) private var app
    @State private var recording = false
    @State private var note: String?
    @State private var recorder = KeyRecorder()

    var body: some View {
        SettingsGroup("Quick message", footer: "Opens a small field over the app you are in. Type, press ↩, and read the answer there. It needs no permission from macOS.") {
            SettingsRow(title: "Quick message from any app", subtitle: "A key that works everywhere on this Mac") {
                Toggle("Quick message from any app", isOn: Binding(get: { key.setting.isOn }, set: { stop(); note = nil; key.turn(on: $0) }))
                    .labelsHidden().toggleStyle(.switch).tint(AcornColor.moss)
                    .accessibilityIdentifier("quick.on")
            }
            if key.setting.isOn {
                RowDivider()
                SettingsRow(title: "Key", subtitle: recording ? "Press the new keys, esc stops" : nil) {
                    HStack(spacing: 8) {
                        if key.setting.combo != QuickKeySetting.standard.combo, !recording {
                            Button { note = nil; key.reset() } label: { Image(systemName: "arrow.uturn.backward") }
                                .buttonStyle(.acornIcon(size: 24))
                                .help("Back to \(QuickKeySetting.standard.combo.display)").accessibilityLabel("Restore the default key")
                        }
                        Button { recording ? stop() : record() } label: {
                            KeyCap(recording ? "Type keys…" : key.setting.combo.display, prominent: true)
                        }
                            .buttonStyle(.plain)
                            .help(recording ? "Press the new keys" : "Change the key")
                            .accessibilityLabel(recording ? "Press the new keys" : "Key \(key.setting.combo.display). Change")
                            .accessibilityIdentifier("quick.key")
                    }
                }
                if let text = note ?? key.problem?.text(key.setting.combo) {
                    HStack(alignment: .firstTextBaseline, spacing: 8) {
                        Image(systemName: "exclamationmark.triangle.fill").foregroundStyle(AcornColor.amber).accessibilityHidden(true)
                        Text(text).foregroundStyle(AcornColor.ink).fixedSize(horizontal: false, vertical: true)
                    }
                    .font(.acornCallout)
                    .padding(.horizontal, 12).padding(.bottom, 10)
                }
            }
            RowDivider()
            SettingsRow(title: "Try it", subtitle: "Also in the command palette: Quick Message") {
                Button("Open") { QuickMessageCenter.shared.open(app) }.buttonStyle(.acornSecondary(small: true))
            }
        }
        .onDisappear { stop() }
    }

    private func record() {
        recording = true
        note = nil
        key.pause()
        recorder.start { event in
            switch event {
            case .cancel: stop()
            case .remove: stop(); key.turn(on: false)
            case .combo(let combo):
                // One that cannot work: say why and keep listening.
                if let text = key.set(combo, keyCode: recorder.keyCode) {
                    note = text
                    if key.setting.combo == combo { stop(); note = nil } else { key.pause() }
                } else {
                    stop()
                }
            }
        }
    }

    private func stop() {
        guard recording else { return }
        recorder.stop()
        recording = false
        key.resume()
    }
}
#endif
