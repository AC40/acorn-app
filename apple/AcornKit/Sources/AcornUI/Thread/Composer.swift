import SwiftUI
import UniformTypeIdentifiers

/// Message composer: text, attachments, brain picker, queue, stop, voice,
/// and the suggestion menu for `/` commands, `$` skills and `@` tags. What it
/// holds and does is in `ComposerModel`; the field and its buttons are in
/// `ComposerMac.swift` and `ComposerPhone.swift`.
struct Composer: View {
    private var bot: Bot
    private var kind: ThreadKind
    /// The suggestion menu never grows taller than this.
    private var menuMaxHeight: CGFloat
    private let store: AcornStore
    private let app: AppModel
    private let focus: ThreadFocus
    private let voiceModeView: ((VoiceModeContext) -> AnyView)?

    @State private var model: ComposerModel
    /// The setup said that a call can start: it does when its sheet is gone.
    @State private var startsCall = false
    @Environment(\.threadTakesCommands) private var isMain
    /// The app's keys and commands are for this field. For actions: nothing is drawn by it.
    private var takesCommands: Bool { isMain && isOn }
    private var isOn: Bool { visit?.isOn ?? true }
    @Environment(\.pageVisit) private var visit
    @AppStorage(BusyDelivery.storageKey) private var busyEnter = BusyDelivery.queue
    @AppStorage(SendKey.storageKey) private var sendKey = SendKey.return
    @AppStorage(SuggestedMessage.key) private var suggests = true
    #if os(macOS)
    @State private var inputHeight: CGFloat = 44
    #else
    @FocusState private var focused: Bool
    #endif

    init(bot: Bot, kind: ThreadKind, focus: ThreadFocus, store: AcornStore, app: AppModel, voiceModeView: ((VoiceModeContext) -> AnyView)?, menuMaxHeight: CGFloat) {
        self.bot = bot
        self.kind = kind
        self.focus = focus
        self.store = store
        self.app = app
        self.menuMaxHeight = menuMaxHeight
        self.voiceModeView = voiceModeView
        // All of it from the start: a call button that comes a moment later would pop in.
        let surroundings = ComposerModel.Surroundings(bot: bot, kind: kind, hasVoiceMode: voiceModeView != nil, busyEnter: _busyEnter.wrappedValue,
                                                      sendKey: _sendKey.wrappedValue, suggests: _suggests.wrappedValue)
        _model = State(initialValue: ComposerModel(surroundings, focus: focus, store: store, app: app))
    }

    /// What the model has to be told when it changes.
    private var surroundings: ComposerModel.Surroundings {
        .init(bot: bot, kind: kind, hasVoiceMode: voiceModeView != nil, busyEnter: busyEnter, sendKey: sendKey, suggests: suggests)
    }

    // In four parts: one long chain is more than the compiler can check.
    var body: some View {
        WhileOnShow { dialogs(drafts(events(layout))) }
    }

    /// The menu, where it can be used.
    private var menu: ComposerModel.Menu? {
        #if os(iOS)
        guard focused else { return nil }
        #endif
        return model.menu
    }

    @ViewBuilder private var layout: some View {
        let menu = menu
        VStack(spacing: 8) {
            if !model.thread.queued.isEmpty {
                QueuedList(thread: model.thread, bot: bot, editingId: model.edit?.item.id, onEdit: model.beginEdit)
            }
            if let error = model.error {
                ErrorMessageView(error)
                    .overlay(alignment: .topTrailing) {
                        Button { withAnimation(Motion.fade) { model.error = nil } } label: { Image(systemName: "xmark") }
                            .buttonStyle(.acornIcon(size: 22)).padding(6)
                            .help("Close").accessibilityLabel("Close the message")
                    }
                    .transition(.opacity)
            }
            DictationSlot(state: model.dictation)
            if let edit = model.edit {
                EditQueuedBar(item: edit.item, onClose: model.endEdit)
                    .acornFloating()
                    .transition(.reveal)
            }
            if let reply = focus.draft.replyTo {
                ReplyQuoteBar(reply: reply, bot: bot) {
                    withAnimation(Motion.exit) { focus.draft.cancelReply() }
                } onTap: {
                    focus.go(to: reply.itemId, seq: reply.seq)
                }
                .acornFloating()
                .transition(.reveal)
            }
            if !focus.draft.quotes.isEmpty {
                DraftQuotesBar(focus: focus, bot: bot)
                    .clipShape(RoundedRectangle(cornerRadius: Radius.l, style: .continuous))
                    .acornFloating()
                    .transition(.reveal)
            }
            #if os(iOS)
            // On the phone the composer lives in the thread's safe-area bar,
            // which takes taps only inside its own frame: the menu is part of
            // the layout (the thread moves up above it, as in Telegram), not
            // an overlay that reaches out over the thread.
            if let menu {
                menuView(menu)
                    .transition(.opacity.combined(with: .scale(scale: 0.98, anchor: .bottom)))
            }
            ComposerPhoneBar(model: model, focused: $focused)
            #else
            ComposerMacBox(model: model)
                .onGeometryChange(for: CGFloat.self) { $0.size.height } action: { inputHeight = $0 }
                // The menu floats above the field, over the thread: its
                // bottom sits 8 points above the field's top.
                .overlay(alignment: .bottom) {
                    if let menu {
                        // Opened by typing: it appears at once, like
                        // Raycast. An animation would trail the keys.
                        menuView(menu)
                            .padding(.bottom, inputHeight + 8)
                    }
                }
            #endif
        }
        #if os(iOS)
        // On the phone the menu is part of the layout: the thread moves up
        // to make room for it, which must not jump.
        .animation(Motion.quick, value: menu == nil)
        #endif
        .threadWidth(beyond: 40)
        .animation(Motion.standard, value: focus.draft.replyTo)
        .animation(Motion.standard, value: focus.draft.quotes.map(\.id))
        .animation(Motion.standard, value: model.edit?.item.id)
    }

    private func menuView(_ menu: ComposerModel.Menu) -> some View {
        SuggestionMenu(groups: menu.groups, highlighted: model.chosen(in: menu)?.id, empty: model.builder.emptyText(for: menu.trigger),
                       maxHeight: menuMaxHeight, onChoose: model.choose, onHover: { model.highlighted = $0 })
            .clipShape(RoundedRectangle(cornerRadius: SuggestionMenu.radius, style: .continuous))
            .acornFloating(radius: SuggestionMenu.radius)
    }

    /// The app's commands, the queue and what is typed.
    private func events(_ content: some View) -> some View {
        content
        .onChange(of: surroundings) { model.around = $1 }
        .onChange(of: app.composerFocusToken) {
            guard takesCommands else { return }
            model.takeTypeAhead()
            model.focusField()
        }
        #if os(macOS)
        .onChange(of: focus.draft.keyboard) { model.focusField() }
        #else
        .onChange(of: focus.draft.keyboard) { focused = true }
        #endif
        .hostsDictation(model.dictation, chat: bot.id, token: app.composerDictateToken) { if takesCommands { model.toggleDictation() } }
        .onChange(of: app.editQueuedToken) {
            if takesCommands, let last = model.thread.queued.last { model.beginEdit(last) }
        }
        .onChange(of: model.thread.queued.map(\.id)) { model.queueChanged() }
        .onChange(of: app.composerAttachToken) { if takesCommands { model.showsFileImporter = true } }
        .onChange(of: app.composerVoiceToken) { if takesCommands { model.callIfPossible() } }
        .onChange(of: start, initial: true) { takeStart() }
        .onChange(of: model.text) { old, new in model.textChanged(from: old, to: new) }
        .onAppear { if kind.side != nil { model.focusField() } }   // opened to write
        .onChange(of: model.trigger?.key) { model.triggerChanged() }
        .onChange(of: model.trigger?.query) { model.highlighted = nil }
    }

    /// The whole draft: kept, taken back, dropped on, quoted into.
    private func drafts(_ content: some View) -> some View {
        content
        .onChange(of: model.current) { model.keepDraft() }
        .onChange(of: model.edit?.item.id) { model.keepDraft() }
        .onAppear { model.takeDraft() }
        #if os(macOS)
        .onChange(of: isMain, initial: true) { takeKeys() }
        #endif
        .onChange(of: focus.draft.editUnsent) { _, id in
            guard let id else { return }
            focus.draft.editUnsent = nil
            model.editUnsent(id)
        }
        .onChange(of: focus.draft.dropped.count) {
            guard !focus.draft.dropped.isEmpty else { return }
            let items = focus.draft.dropped
            focus.draft.dropped = []
            model.attached.add(dropped: items, store: store)
            model.focusField()
        }
        .onChange(of: focus.draft.notice) { _, text in
            guard let text else { return }
            focus.draft.notice = nil
            app.notice = .init(text: text, symbol: "text.quote")
        }
        .onChange(of: app.composerQuote, initial: true) { takeQuote() }
        // Esc only counts as the second one right after the first.
        .task(id: model.escapeArmed) {
            guard model.escapeArmed != nil else { return }
            try? await Task.sleep(for: .seconds(3))
            if !Task.isCancelled { model.escapeArmed = nil }
        }
        .onChange(of: model.busy) { model.escapeArmed = nil }
        // Only for a chat somebody looks at: a suggestion costs a request to a model.
        .visitTask(id: model.answer?.id) {
            guard let answer = model.answer else { return }
            await model.suggested.ask(answer, thread: model.thread, store: store) { isOn && model.current.isEmpty }
        }
    }

    /// The chat is on screen again.
    private func cameBack() {
        #if os(macOS)
        takeKeys()
        #endif
        model.takeLastDraft()
        takeQuote()
        takeStart()
    }

    private var start: ComposerStart? { takesCommands && kind.isChat && app.composerStart?.chat == bot.id ? app.composerStart : nil }

    /// The chat was opened by a control or a widget, to write or to call.
    private func takeStart() {
        guard let start else { return }
        app.composerStart = nil
        if start.kind == .call { return model.callIfPossible() }
        // While the chat slides in, the iPhone gives the keyboard to nobody.
        Task { try? await Task.sleep(for: .milliseconds(450)); model.focusField() }
    }

    /// Words from a file or a page, meant for this chat.
    private func takeQuote() {
        guard takesCommands, let q = app.composerQuote, q.chat == bot.id else { return }
        app.composerQuote = nil
        // The files of this bot were open over the thread.
        model.panel = nil
        focus.draft.quote(q.quote)
    }

    #if os(macOS)
    /// Esc and ⌘Return pressed outside the field belong to the message field
    /// that takes the commands: the chat's, or an open task's.
    private func takeKeys() {
        guard takesCommands else { return }
        app.composerEscape = { [weak model] in model?.escape() ?? false }
        app.composerHasDraft = { [weak model] in model?.hasDraft ?? false }
        app.composerSendFromComment = { [weak model] in
            guard let model, model.focus.draft.isCommenting else { return false }
            model.send()
            return true
        }
    }
    #endif

    /// Loading ahead, and what opens over the thread.
    private func dialogs(_ content: some View) -> some View {
        content
        .onChange(of: visit?.number) { cameBack() }
        .visitTask(id: bot.id) { await model.prepare() }
        .fileImporter(isPresented: $model.showsFileImporter, allowedContentTypes: [.item], allowsMultipleSelection: true) { result in
            if case .success(let urls) = result { model.attached.add(urls, store: store) }
        }
        .sheet(item: $model.panel) { panel in panelView(panel) }
        .sheet(isPresented: $model.preparesCall, onDismiss: { if startsCall { startsCall = false; model.showsVoice = true } }) {
            CallSetupSheet(bot: bot) { startsCall = true; model.preparesCall = false }
        }
        #if os(iOS)
        .fullScreenCover(isPresented: $model.showsVoice) { voiceView }
        #else
        .onChange(of: app.composerCaptureToken) { if takesCommands { model.capture(app.composerCaptureKind) } }
        .sheet(isPresented: $model.showsVoice) { voiceView.frame(minWidth: 520, minHeight: 560) }
        #endif
    }

    @ViewBuilder private var voiceView: some View {
        if let voiceModeView {
            voiceModeView(VoiceModeContext(store: store, bot: bot, thread: model.thread, dismiss: { model.showsVoice = false }))
                .onAppear { UsageNumbers.shared.used(.voice) }
        }
    }

    @ViewBuilder private func panelView(_ panel: ComposerPanel) -> some View {
        switch panel {
        case .routine(let words):
            RoutineEditor(routine: nil, botId: bot.id, prefill: words)
        case .help:
            ComposerHelpSheet(bot: bot, builder: model.builder)
        case .markup(let file):
            ImageMarkupSheet(file: file) { name, mime, data in model.attached.replace(file, name: name, mime: mime, data: data, store: store) }
        #if os(macOS)
        case .screenAccess(let kind):
            ScreenAccessSheet(kind: kind, onAllowed: { model.capture(kind) }, onReopen: model.reopenApp)
        #endif
        case .files:
            #if os(macOS)
            VStack(spacing: 0) {
                FilesView(root: .bot(model.filesBotId))
                Divider()
                HStack { Spacer(); Button("Done") { model.panel = nil }.buttonStyle(.acornSecondary(small: true)).keyboardShortcut(.cancelAction) }
                    .padding(.horizontal, 20).padding(.vertical, 12)
            }
            .frame(width: 680, height: 520)
            #else
            NavigationStack {
                FilesView(root: .bot(model.filesBotId))
                    .navigationBarTitleDisplayMode(.inline)
                    .toolbar { ToolbarItem(placement: .confirmationAction) { Button("Done") { model.panel = nil } } }
            }
            #endif
        }
    }
}

// MARK: - Pieces of both fields

/// The files of the message, while there are any.
struct ComposerFileRow: View {
    var model: ComposerModel

    var body: some View {
        if !model.attached.isEmpty || model.attached.reading > 0 {
            DraftFileRow(files: model.attached, onDraw: { model.panel = .markup($0) }, onText: model.putBack)
        }
    }
}

/// The round button at the end: send, stop, or start a call.
struct ComposerMainButton: View {
    var model: ComposerModel

    var body: some View {
        let action = model.mainAction
        Button { model.perform(action) } label: { label(action) }
            .buttonStyle(.plain)
            .disabled(action == .send && !model.canSend)
            .keyboardShortcut(shortcut(action))
            #if os(macOS)
            .help(help(action))
            #endif
            .accessibilityLabel(words(action))
            .accessibilityIdentifier(identifier(action))
            .contextMenu {
                // While the bot works, a long press offers the other actions.
                if PlatformTouch.isTouch, action == .send, model.busy, model.edit == nil, model.kind.isChat {
                    ForEach(BusyDelivery.allCases.filter { $0 != .steer || model.bot.status.canSteer }) { how in
                        Button { model.send(how) } label: { Label(how.title, systemImage: how.symbol) }
                    }
                }
            }
            .id(action)
            .transition(.pop)
    }

    private func label(_ action: ComposerModel.MainAction) -> some View {
        #if os(macOS)
        Image(systemName: symbol(action)).font(.system(size: action == .stop ? 11 : 13, weight: .bold))
            .foregroundStyle(action == .stop ? AcornColor.onInk : AcornColor.onAccent)
            .frame(width: textScaled(30), height: textScaled(30))
            .background(action == .stop ? AcornColor.ink : action == .call || model.canSend ? AcornColor.accent : AcornColor.inkTertiary.opacity(0.5), in: Circle())
        #else
        // The microphone in the field is dictation; the waveform is a call.
        Image(systemName: symbol(action)).font(.system(size: action == .stop ? 15 : action == .call ? 18 : 17, weight: action == .call ? .semibold : .bold))
            .foregroundStyle(action != .send ? AcornColor.ink : model.canSend ? AcornColor.onAccent : AcornColor.inkTertiary)
            .frame(width: textScaled(46), height: textScaled(46))
            .acornFloating(in: Circle(), tint: action == .send && model.canSend ? AcornColor.accent : nil)
            .contentShape(Circle())
        #endif
    }

    /// The bot answers while it works: sending is nothing special then.
    private var talks: Bool { !model.busy || (model.primary == .queue && model.kind.isChat) }

    private func symbol(_ action: ComposerModel.MainAction) -> String {
        switch action {
        case .stop: "stop.fill"
        case .call: "waveform"
        case .send: model.edit != nil ? "checkmark" : talks ? "arrow.up" : model.primary.symbol
        }
    }

    private func words(_ action: ComposerModel.MainAction) -> String {
        switch action {
        case .stop: return String(localized: "Stop")
        case .call: return String(localized: "Voice mode")
        case .send:
            if model.edit != nil { return String(localized: "Save the change") }
            if talks { return String(localized: "Send") }
            switch model.primary {
            case .queue: return String(localized: "Queue message")
            case .steer: return String(localized: "Steer: send while it works")
            case .now: return String(localized: "Send now")
            }
        }
    }

    private func identifier(_ action: ComposerModel.MainAction) -> String {
        switch action {
        case .send: "composer.send"
        case .stop: "composer.stop"
        case .call: "composer.voice"
        }
    }

    private func shortcut(_ action: ComposerModel.MainAction) -> KeyboardShortcut? {
        #if os(macOS)
        action == .stop ? AppAction.stop.combo?.keyboardShortcut : nil
        #else
        // For a keyboard on an iPad.
        action == .send ? KeyboardShortcut(.return, modifiers: .command) : nil
        #endif
    }

    #if os(macOS)
    private func help(_ action: ComposerModel.MainAction) -> String {
        switch action {
        case .stop: return AppAction.stop.hint(String(localized: "Stop"))
        case .call: return AppAction.voice.hint(String(localized: "Voice mode"))
        case .send:
            let sendKey = model.around.sendKey
            if model.edit != nil { return String(localized: "Save the change (\(sendKey.keys))") }
            guard model.busy else { return String(localized: "Send (\(sendKey.keys))") }
            if case .task = model.kind { return String(localized: "The task reads it at once (\(sendKey.keys))") }
            let first = "\(model.primary.title) (\(sendKey.keys))"
            return model.alternate.map { "\(first) · \($0.title) (\(sendKey.alternateKeys))" } ?? first
        }
    }
    #endif
}

/// Shows the brain and opens the picker.
struct ComposerBrainButton<Label: View>: View {
    @Bindable var model: ComposerModel
    /// Drawn with the brain that answers now: a stand-in while the bot's own is out.
    @ViewBuilder var label: (Brain) -> Label

    var body: some View {
        let bot = model.bot, store = model.store, app = model.app
        let shown = bot.fallbackNow?.brain ?? bot.brain
        Button { model.showsPicker.toggle() } label: { label(shown).fingerSized() }
            .buttonStyle(.plain)
            .disabled(!store.maySetUp)
            .help(bot.fallbackNow.map { StandInNote.words($0, bot: bot, store: store) } ?? AppAction.brain.hint(String(localized: "Choose the brain")))
            .accessibilityLabel("Brain: \(store.sourceName(for: shown)) \(store.modelName(for: shown) ?? "")")
            .accessibilityIdentifier("composer.brain")
            .popover(isPresented: $model.showsPicker, arrowEdge: .top) {
                VStack(alignment: .leading, spacing: 0) {
                    if bot.fallbackNow != nil {
                        StandInNote(bot: bot).padding(.horizontal, 14).padding(.top, 12).padding(.bottom, 4)
                    }
                    BrainPicker(current: bot.brain, botId: bot.id, proposed: model.proposedBrain, onSelect: model.switchBrain, onClose: { model.showsPicker = false })
                }
                .onDisappear { model.proposedBrain = nil }
                .presentationCompactAdaptation(.sheet)
                .acornPartSheet()
            }
            .onChange(of: app.showsBrainPickerFor) { _, id in
                if id == bot.id { model.showsPicker = true; app.showsBrainPickerFor = nil }
            }
    }
}

extension BusyDelivery {
    var symbol: String {
        switch self {
        case .queue: "text.bubble"
        case .steer: "arrow.turn.down.right"
        case .now: "forward.end.fill"
        }
    }

    /// What the choice does, for Settings.
    static func note(_ how: BusyDelivery) -> String {
        switch how {
        case .queue: String(localized: "The bot answers you and goes on with its work.")
        case .steer: String(localized: "The bot reads the message at its next step, without stopping. Bots that cannot do this answer you beside it.")
        case .now: String(localized: "The bot stops and answers the message at once.")
        }
    }
}
