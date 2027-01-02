#if os(macOS)
import AcornBlob
import SwiftUI

struct QuickMessageView: View {
    var message: QuickMessage
    var isVisible: () -> Bool
    var takeKeys: () -> Void
    var close: () -> Void
    var reshaped: () -> Void
    var takeDisplay: () async throws -> Data = { try await ScreenGrab.takeDisplay(under: NSEvent.mouseLocation, without: []) }
    @Environment(AppModel.self) private var app
    @AppStorage("appearance") private var appearance: AppearanceMode = .system

    var body: some View {
        VStack(spacing: 0) {
            Group {
                if let lock = app.system?.lock, lock.isLocked {
                    AppLockScreen(lock: lock, isSmall: true).frame(height: 180)
                } else if let store = app.store, !app.isOnboarding {
                    QuickMessageBody(message: message, isVisible: isVisible, close: close, takeDisplay: takeDisplay).environment(store)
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
        .onChange(of: app.system?.lock.isAsking == true) { _, asks in if !asks { takeKeys() } }
        .acornThemed()
        .preferredColorScheme(appearance.colorScheme)
    }
}

struct QuickMessageBody: View {
    @Bindable var message: QuickMessage
    var isVisible: () -> Bool
    var close: () -> Void
    var takeDisplay: () async throws -> Data
    @Environment(AppModel.self) private var app
    @Environment(AcornStore.self) private var store
    @State private var answerHeight: CGFloat = 0

    static let displayKey = KeyCombo("3", [.command, .option])

    private var phase: QuickMessage.Phase { message.phase(in: store) }

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            field
            if let error = message.error {
                RowDivider(inset: 0)
                ErrorMessageView(error).closable { message.error = nil }.padding(14)
            }
            if message.needsScreenAccess {
                RowDivider(inset: 0)
                ScreenAccessNote { message.needsScreenAccess = false }.padding(14)
            }
            if phase != .writing {
                RowDivider(inset: 0)
                outcome
            }
            RowDivider(inset: 0)
            footer
        }
        .modifier(DropOverlay(onField: message.dropOnField, onOver: { message.dragged(over: $0) }, take: { message.attach(dropped: $0, in: store) },
                              hint: { ImportDropHint(symbol: "arrow.down.doc", text: String(localized: "Drop to attach")) }))
        .onChange(of: ObjectIdentifier(store), initial: true) { message.use(store) }
        .onAppear {
            message.editor.focus()
            if isVisible() { message.markSeen(in: store) }
        }
        .onChange(of: phase) { _, now in
            if now == .answered, isVisible() { message.markSeen(in: store) }
        }
    }

    private var field: some View {
        VStack(alignment: .leading, spacing: 8) {
            line
            if message.attached.isInUse {
                DraftFileRow(files: message.attached, onText: { message.putBack($0, in: store) })
                    .fixedSize(horizontal: false, vertical: true)
            }
        }
        .padding(14)
    }

    private var placeholder: String { message.bot(in: store).map { String(localized: "Message \($0.name)…") } ?? String(localized: "Message a bot…") }

    private var textView: some View {
        ComposerTextView(text: $message.text, selection: $message.selection, editor: message.editor,
                         font: .systemFont(ofSize: TextScale.points(16)), maxLines: 6, identifier: "quick.text", takesDroppedPictures: true,
                         onKey: { message.handleKey($0, in: store, close: close) },
                         onFiles: { message.attach($0, in: store) },
                         onImage: { message.attach(picture: $0, in: store) },
                         onLongText: { message.attach(longText: $0, in: store) },
                         onDropTargeted: { message.dragged(overField: $0) })
            .overlay(alignment: .topLeading) {
                if message.text.isEmpty {
                    Text(placeholder).font(.system(size: 16)).foregroundStyle(AcornColor.inkTertiary).lineLimit(1)
                        .allowsHitTesting(false)
                        .accessibilityHidden(true)
                }
            }
            .accessibilityLabel(placeholder)
    }

    private var line: some View {
        let canSend = message.canSend(in: store)
        return HStack(alignment: .top, spacing: 12) {
            botMenu
            textView.frame(maxWidth: .infinity).padding(.top, textScaled(5))
            Button { message.attachDisplay(in: store, take: takeDisplay) } label: { Image(systemName: "camera.viewfinder") }
                .buttonStyle(.acornIcon(size: 28))
                .keyboardShortcut(Self.displayKey.keyboardShortcut)
                .help("Attach a picture of this screen (\(Self.displayKey.display))")
                .accessibilityLabel("Attach a picture of this screen")
                .accessibilityIdentifier("quick.display")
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
    }

    private var botMenu: some View {
        Menu {
            ForEach(store.bots) { b in
                Button { message.choose(b.id) } label: { BotMenuLabel(bot: b) }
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
        .accessibilityValue(message.bot(in: store)?.name ?? String(localized: "None"))
    }

    private var outcome: some View {
        let answers = message.answers(in: store)
        let approvals = message.approvals(in: store)
        let files = message.sentFiles(in: store)
        return ScrollView {
            VStack(alignment: .leading, spacing: 12) {
                if let text = message.sent?.draft.text, !text.isEmpty {
                    Text(text).font(.acornCallout).foregroundStyle(AcornColor.inkSecondary).lineLimit(2)
                        .accessibilityLabel("You wrote: \(text)")
                }
                if !files.isEmpty { QuickSentFiles(files: files) }
                ForEach(answers) { item in
                    if case .error(let data) = item.payload {
                        ErrorMessageView(AcornError(code: data.code ?? "error", message: item.text ?? String(localized: "Something went wrong."), hint: data.hint))
                    } else {
                        MarkdownView(item.text ?? "", size: .body)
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
        .frame(minHeight: 44, maxHeight: min(max(answerHeight, 44), 400))
        .approvalKeys(for: approvals)
    }

    @ViewBuilder private var status: some View {
        let bot = store.bot(message.sent?.ownerId ?? message.botId)
        let name = bot?.name ?? String(localized: "The bot")
        switch phase {
        case .writing, .answered: EmptyView()
        case .sending: working(String(localized: "Sending"))
        case .offline, .refused:
            if let item = message.item(in: store), let send = item.localSend { UnsentFooter(item: item, send: send).font(.acornCallout) }
        case .waiting: working(String(localized: "\(name) finishes something else first"))
        case .working:
            if bot?.status.state == .waitingApproval {
                if message.approvals(in: store).isEmpty {
                    Text("\(name) asks you something. Open the chat to answer.").font(.acornCallout).foregroundStyle(AcornColor.ink)
                }
            } else {
                working(bot?.status.detail.flatMap { $0.isEmpty ? nil : $0 } ?? String(localized: "\(name) is working"))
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

    private var footer: some View {
        HStack(spacing: 14) {
            hint("↩", String(localized: "Send"))
            hint("⇥", String(localized: "Next bot"))
            hint("esc", String(localized: "Close"))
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
        guard let id = message.sent?.ownerId ?? message.bot(in: store)?.id else { return }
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

struct QuickSentFiles: View {
    var files: [AttachmentRef]
    @Environment(AcornStore.self) private var store

    var body: some View {
        FlowLayout(spacing: 6) {
            ForEach(files) { file in
                if file.isImage {
                    Color.clear.frame(width: DraftFileRow.pictureSide, height: DraftFileRow.pictureSide)
                        .overlay { RemoteImage(url: file.url, api: store.api, maxPixel: 220).scaledToFill() }
                        .acornClipped(radius: Radius.m)
                } else {
                    HStack(spacing: 6) {
                        Image(systemName: FileIcon.symbol(name: file.name, mime: file.mimeType, isDir: false)).foregroundStyle(AcornColor.accent)
                        Text(file.name).foregroundStyle(AcornColor.inkSecondary).lineLimit(1).truncationMode(.middle)
                    }
                    .font(.acornCallout)
                    .padding(.horizontal, 9).padding(.vertical, 5)
                    .acornSurface(AcornColor.control, radius: Radius.m)
                }
            }
        }
        .accessibilityElement(children: .ignore)
        .accessibilityLabel("You sent: \(files.map(\.name).allOf)")
        .accessibilityIdentifier("quick.sentFiles")
    }
}

struct QuickMessageSettings: View {
    var body: some View {
        GlobalKeySettings(key: QuickMessageCenter.shared.key, title: String(localized: "Quick message"),
                          use: String(localized: "Opens a message field over any app."), id: "quick")
        GlobalKeySettings(key: QuickMessageCenter.shared.ask.key, title: String(localized: "Ask about the screen"),
                          use: String(localized: "Freezes the screen. Click a window or a button, or drag an area, and ask a bot about it. Acorn can find buttons and fields only when it may use Accessibility."),
                          id: "ask")
    }
}

struct GlobalKeySettings: View {
    var key: QuickKey
    var title: String
    var use: String
    var id: String
    @State private var recording = false
    @State private var note: String?
    @State private var recorder = KeyRecorder()

    var body: some View {
        SettingsGroup(title) {
            SettingsRow(title: String(localized: "Global shortcut"), subtitle: use) {
                Toggle("Global shortcut", isOn: Binding(get: { key.setting.isOn }, set: { stop(); note = nil; key.turn(on: $0) }))
                    .labelsHidden().toggleStyle(.switch).tint(AcornColor.moss)
                    .accessibilityIdentifier("\(id).on")
            }
            if key.setting.isOn {
                RowDivider()
                SettingsRow(title: String(localized: "Shortcut"), subtitle: recording ? String(localized: "Press new shortcut, or Esc to cancel") : nil) {
                    HStack(spacing: 8) {
                        if key.setting.combo != key.slot.standard.combo, !recording {
                            Button { note = nil; key.reset() } label: { Image(systemName: "arrow.uturn.backward") }
                                .buttonStyle(.acornIcon(size: 24))
                                .help("Reset to \(key.slot.standard.combo.display)").accessibilityLabel("Reset to default")
                        }
                        Button { recording ? stop() : record() } label: {
                            KeyCap(recording ? String(localized: "Press keys…") : key.setting.combo.display, prominent: true)
                        }
                            .buttonStyle(.plain)
                            .help(recording ? "Press new shortcut" : "Change shortcut")
                            .accessibilityLabel(recording ? "Press new shortcut" : "Key \(key.setting.combo.display). Change")
                            .accessibilityIdentifier("\(id).key")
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
        }
        .onDisappear { stop() }
    }

    private func record() {
        recording = true
        note = nil
        recorder.start { event in
            switch event {
            case .cancel: stop()
            case .remove: stop(); key.turn(on: false)
            case .combo(let combo):
                if let text = key.set(combo, keyCode: recorder.keyCode) {
                    note = text
                } else {
                    stop()
                }
            }
        }
        for k in QuickMessageCenter.shared.keys { k.pause() }
    }

    private func stop() {
        guard recording else { return }
        recorder.stop()
        recording = false
        for k in QuickMessageCenter.shared.keys { k.resume() }
    }
}
#endif
