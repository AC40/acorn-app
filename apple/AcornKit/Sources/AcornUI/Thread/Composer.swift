import AcornBlob
import SwiftUI
import UniformTypeIdentifiers
#if os(iOS)
import PhotosUI
#endif

/// A sheet the message field opens for a command.
enum ComposerPanel: Identifiable {
    case routine(String)
    case files
    case help
    /// Draw on an attached picture.
    case markup(DraftFile)
    #if os(macOS)
    /// Why a screenshot needs a permission.
    case screenAccess(ScreenGrab.Kind)
    #endif
    var id: String {
        switch self {
        case .routine(let s): return "routine:" + s
        case .files: return "files"
        case .help: return "help"
        case .markup(let f): return "markup:" + f.id
        #if os(macOS)
        case .screenAccess: return "screenAccess"
        #endif
        }
    }
}

/// Message composer: text, attachments, brain picker, queue, stop, voice,
/// and the suggestion menu for `/` commands, `$` skills and `@` tags.
struct Composer: View {
    var bot: Bot
    var thread: ThreadStore
    /// The suggestion menu never grows taller than this.
    var menuMaxHeight: CGFloat = 300

    @Environment(AcornStore.self) private var store
    @Environment(AppModel.self) private var app
    @Environment(\.voiceModeView) private var voiceModeView
    /// Set in a group's thread: no brain, voice or bot commands there.
    @Environment(\.threadGroup) private var group
    /// Set in a background task's thread: what is written goes to its work at once.
    @Environment(\.threadTask) private var task
    /// Set in a side question's thread.
    @Environment(\.threadSide) private var side
    @Environment(\.threadTakesCommands) private var takesCommands
    /// The message the user replies to (set from the thread).
    @Environment(ThreadFocus.self) private var focus: ThreadFocus?
    @State private var text = ""
    @State private var selection: TextSelection?
    /// What the user tagged with `@`; dropped when its text is deleted.
    @State private var mentions: [Mention] = []
    @State private var attached = DraftFiles()
    @State private var error: AcornError?
    #if os(iOS)
    /// The text needs more than one line (stays on until it is empty).
    @State private var manyLines = false
    /// Room for the text next to the buttons.
    @State private var fieldWidth: CGFloat = 0
    #endif
    @State private var showsPicker = false
    /// A brain from the menu or `/model` that the picker must ask about.
    @State private var proposedBrain: Brain?
    @State private var showsFileImporter = false
    @State private var showsVoice = false
    @State private var dictation = ComposerDictation()
    @State private var panel: ComposerPanel?
    /// The menu row the arrow keys are on (nil: the first).
    @State private var highlighted: String?
    /// The trigger the reader closed with Escape; the menu stays closed until it changes.
    @State private var dismissed: String?
    @State private var files: [IndexedFile] = []
    @State private var filesLoading = false
    @State private var inputHeight: CGFloat = 44
    #if os(iOS)
    @State private var photoItems: [PhotosPickerItem] = []
    @State private var showsPhotos = false
    @State private var showsCamera = false
    #endif
    @FocusState private var focused: Bool
    #if os(macOS)
    /// The Mac field is an AppKit text view; these mirror its state.
    @State private var editor = ComposerEditor()
    @State private var macSelection = NSRange(location: 0, length: 0)
    @State private var macFocused = false
    #endif
    #if os(iOS)
    /// The text changes from a draft that comes back, not from a paste.
    @State private var puttingBack = false
    #endif
    /// The sent message ↑ brought back, and where it is in the list.
    @State private var recall: (index: Int, text: String)?
    /// What Enter does while the bot works (Settings, per device).
    @AppStorage(BusyDelivery.storageKey) private var busyEnterRaw = BusyDelivery.queue.rawValue
    /// The queued message being changed in the field, and what the field
    /// held before (it comes back after the edit).
    @State private var editing: Item?
    @State private var held: MessageDraft?
    /// Esc was pressed once while the bot works; a second one stops it.
    @State private var escapeArmed: Date?
    @AppStorage(SendKey.storageKey) private var sendKey: SendKey = .return
    @State private var suggested = SuggestedMessage()
    @AppStorage(SuggestedMessage.key) private var suggests = true

    /// Everything in the field.
    private var current: MessageDraft {
        MessageDraft(text: text, mentions: mentions, files: attached.list, replyTo: focus?.replyTo, quotes: focus?.quotes ?? [])
    }

    private var busy: Bool { bot.status.state.isBusy }
    /// Enter's action while the bot works; a steer the brain cannot take is a queue.
    /// In a group a message always waits its turn.
    private var primary: BusyDelivery {
        if inTask { return bot.status.canSteer ? .steer : .now }
        return inGroup || side != nil ? .queue : (BusyDelivery(rawValue: busyEnterRaw) ?? .queue).effective(canSteer: bot.status.canSteer)
    }
    /// ⌥↩ on the Mac, the other main action (none in a group).
    private var alternate: BusyDelivery { inTask ? primary : inGroup || side != nil ? .queue : primary.alternate(canSteer: bot.status.canSteer) }
    private var inGroup: Bool { group != nil }
    private var inTask: Bool { task != nil }
    /// A thread that is not a bot's own chat.
    private var limited: Bool { inGroup || inTask || side != nil }
    /// The message can run beside the chat instead of in it.
    private var canBackground: Bool { !limited && editing == nil && store.tasksSupported && canSend }
    /// Whose files `@` lists: the bot's, in a group the lead's.
    private var fileBotId: String { task?.workerId ?? side?.botId ?? group?.memberIds.first ?? bot.id }
    private var hasText: Bool { !text.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty }
    /// Files may still be on their way to the server: the message waits for
    /// them, the user does not.
    private var canSend: Bool { current.canSend && attached.reading == 0 }

    /// The answer a suggestion would follow, nil when none is wanted.
    private var answer: Item? {
        guard suggests, !busy, !limited, editing == nil else { return nil }
        return SuggestedMessage.answer(in: thread)
    }
    /// The suggested next message, while the field is empty.
    private var suggestion: String? {
        guard current.isEmpty, attached.reading == 0, !dictation.isOn else { return nil }
        return suggested.text(for: answer?.id)
    }

    private var placeholder: String {
        if editing != nil { return "Change the queued message…" }
        if escapeArmed != nil { return "Esc again to stop \(bot.name)" }
        if inTask { return busy ? "Change what the task does…" : "Ask for more…" }
        if let suggestion { return suggestion }
        if side != nil { return busy ? "Ask more. It is read next…" : "Ask \(bot.name) on the side…" }
        guard busy else { return "Message \(bot.name)…" }
        switch primary {
        case .queue: return "Queue a message for \(bot.name)…"
        case .steer: return "Tell \(bot.name) while it works…"
        case .now: return "Message \(bot.name) now…"
        }
    }

    // MARK: Suggestions

    private var builder: SuggestionBuilder {
        SuggestionBuilder(store: store, bot: bot, voiceAvailable: voiceModeView != nil && !limited, files: files, group: group, inTask: inTask || side != nil)
    }

    /// The cursor, when the field reports one that belongs to the text.
    private var cursor: String.Index? {
        #if os(macOS)
        let utf16 = text.utf16
        guard let u = utf16.index(utf16.startIndex, offsetBy: NSMaxRange(macSelection), limitedBy: utf16.endIndex),
              let i = String.Index(u, within: text) else { return nil }
        return i
        #else
        guard let selection, case .selection(let range) = selection.indices,
              let i = String.Index(range.upperBound, within: text), i <= text.endIndex else { return nil }
        return i
        #endif
    }

    private var fieldFocused: Bool {
        #if os(macOS)
        macFocused
        #else
        focused
        #endif
    }

    /// Gives the field the keyboard (once it is on screen).
    private func focusField() {
        #if os(macOS)
        editor.focus()
        if !editor.hasFocus {
            Task {
                try? await Task.sleep(for: .milliseconds(60))
                editor.focus()
            }
        }
        #else
        focused = true
        #endif
    }

    /// Puts the cursor at `index` in the text (set the text first).
    private func setCursor(_ index: String.Index) {
        #if os(macOS)
        macSelection = NSRange(location: text.utf16.distance(from: text.utf16.startIndex, to: index), length: 0)
        #else
        Task { selection = TextSelection(insertionPoint: index) }
        #endif
    }

    /// The user's earlier messages in this thread, oldest first, for ↑ and ↓.
    private var sentMessages: [String] {
        let queued = Set(thread.queued.map(\.id))
        var out: [String] = []
        for item in thread.items where !queued.contains(item.id) {
            guard case .userMessage = item.payload, let t = item.text?.trimmingCharacters(in: .whitespacesAndNewlines),
                  !t.isEmpty, out.last != t else { continue }
            out.append(t)
        }
        return out
    }

    private var trigger: ComposerTrigger? { ComposerTokens.trigger(in: text, cursor: cursor) }

    private func dismissKey(_ t: ComposerTrigger) -> String { t.key + "\(text.distance(from: text.startIndex, to: t.range.lowerBound))" }

    /// The menu's content when it is open.
    private var menu: (trigger: ComposerTrigger, groups: [SuggestionGroup], rows: [Suggestion])? {
        guard let t = trigger, dismissed != dismissKey(t), builder.shows(t) else { return nil }
        #if os(iOS)
        guard focused else { return nil }
        #endif
        let groups = builder.groups(for: t)
        return (t, groups, groups.flatMap(\.items))
    }

    /// The highlighted row: the one the arrows chose, else the current
    /// model or level when nothing is typed, else the first.
    private func current(in rows: [Suggestion]) -> Suggestion? {
        rows.first { $0.id == highlighted }
            ?? (trigger?.query.isEmpty == true ? rows.first { $0.trailing == "current" } : nil)
            ?? rows.first
    }

    // In four parts: one long chain is more than the compiler can check.
    var body: some View {
        dialogs(drafts(events(layout)))
    }

    @ViewBuilder private var layout: some View {
        let menu = menu
        VStack(spacing: 8) {
            if !thread.queued.isEmpty {
                QueuedList(thread: thread, bot: bot, editingId: editing?.id, onEdit: beginEdit)
            }
            if let error {
                ErrorMessageView(error)
                    .overlay(alignment: .topTrailing) {
                        Button { withAnimation(Motion.fade) { self.error = nil } } label: { Image(systemName: "xmark") }
                            .buttonStyle(.acornIcon(size: 22)).padding(6)
                            .help("Close").accessibilityLabel("Close the message")
                    }
                    .transition(.opacity)
            }
            DictationSlot(state: dictation)
            if let editing {
                EditQueuedBar(item: editing, onClose: { endEdit(restore: true) })
                    .acornFloating()
                    .transition(.reveal)
            }
            if let reply = focus?.replyTo {
                ReplyQuoteBar(reply: reply, bot: bot) {
                    withAnimation(Motion.gentle(Motion.exit)) { focus?.replyTo = nil }
                } onTap: {
                    focus?.go(to: reply.itemId, seq: reply.seq)
                }
                .acornFloating()
                .transition(.reveal)
            }
            if let focus, !focus.quotes.isEmpty {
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
            input
            #else
            input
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
        .animation(Motion.gentle(Motion.quick), value: menu == nil)
        #endif
        .threadWidth(beyond: 40)
        .animation(Motion.gentle(Motion.standard), value: focus?.replyTo)
        .animation(Motion.gentle(Motion.standard), value: focus?.quotes.map(\.id))
        .animation(Motion.gentle(Motion.standard), value: editing?.id)
    }

    /// Keys, the queue and what is typed.
    private func events(_ content: some View) -> some View {
        content
        .onChange(of: app.composerFocusToken) {
            guard takesCommands else { return }
            if !app.composerTypeAhead.isEmpty {
                text += app.composerTypeAhead
                app.composerTypeAhead = ""
                // The cursor after what was typed (focusing would select it all).
                setCursor(text.endIndex)
            }
            focusField()
        }
        .onChange(of: focus?.composerFocus) { focusField() }
        .hostsDictation(dictation, chat: bot.id, token: app.composerDictateToken) { if takesCommands { toggleDictation() } }
        .onChange(of: app.composerBackgroundToken) { if takesCommands { runInBackground() } }
        .onChange(of: app.editQueuedToken) {
            if takesCommands, let last = thread.queued.last { beginEdit(last) }
        }
        .onChange(of: thread.queued.map(\.id)) { _, ids in
            // Its turn took the message while it was being changed.
            if let editing, !ids.contains(editing.id) {
                self.editing = nil
                held = nil
                error = AcornError(code: "not_queued", message: "Too late to change that message: \(bot.name) already started on it.",
                                   hint: "Your text is still here. Send it as a new message, or clear it.")
                Haptics.error()
            }
        }
        .onChange(of: app.composerAttachToken) { if takesCommands { showsFileImporter = true } }
        .onChange(of: app.composerVoiceToken) { if takesCommands, voiceModeView != nil { showsVoice = true } }
        .onChange(of: text) { old, new in
            #if os(iOS)
            // The field says only what it holds now, so a long paste is
            // found by what it gained.
            if let paste = LongPaste.inserted(old, new), !puttingBack {
                text = ComposerEdit(range: NSRange(location: paste.range.location, length: (paste.text as NSString).length), text: "", selection: NSRange())
                    .applied(to: new)
                addPaste(paste.text)
                return
            }
            puttingBack = false
            // Return in a list item: the new line gets the next marker.
            if let edit = Self.listContinuation(old, new) {
                text = edit.applied(to: old)
                let u = text.utf16
                if let i = u.index(u.startIndex, offsetBy: edit.selection.location, limitedBy: u.endIndex), let c = String.Index(i, within: text) {
                    setCursor(c)
                }
                return
            }
            #endif
            dictation.textChanged(to: new, center: .shared)
            if let r = recall, r.text != new { recall = nil }
            // ":smile:" typed to the end becomes the emoji.
            if new.count == old.count + 1, let cursor, let done = ComposerTokens.finishedEmoji(in: new, cursor: cursor) {
                replace(done.range, with: done.emoji)
                return
            }
            let kept = ComposerTokens.activeMentions(mentions, in: new)
            if kept.count != mentions.count { mentions = kept }
        }
        .onAppear { if side != nil { focusField() } }   // opened to write
        .onChange(of: trigger?.key) { _, key in
            if key == nil { dismissed = nil }
            prepare(for: trigger)
        }
        .onChange(of: trigger?.query) { _, _ in highlighted = nil }
    }

    /// The whole draft: kept, taken back, dropped on, quoted into.
    private func drafts(_ content: some View) -> some View {
        content
        // While a queued message is changed, the draft is what comes back after it.
        .onChange(of: current) { _, new in
            thread.draft = editing == nil ? new : held ?? MessageDraft()
            thread.queuedEdit = editing.map { ($0, new) }
        }
        .onChange(of: editing?.id) { _, id in if id == nil { thread.queuedEdit = nil } }
        .onAppear {
            attached.onError = { e in
                error = e
                Haptics.error()
            }
            if current.isEmpty, editing == nil, let e = thread.queuedEdit, thread.queued.contains(where: { $0.id == e.item.id }) {
                held = thread.draft
                editing = e.item
                put(e.draft)
            } else if current.isEmpty, !thread.draft.isEmpty { put(thread.draft) }
        }
        #if os(macOS)
        // Set again when the bot changes: they hold its state (idle, busy).
        .onChange(of: bot, initial: true) { takeKeys() }
        .onChange(of: takesCommands) { takeKeys() }
        #endif
        .onChange(of: focus?.editUnsent) { _, id in
            guard let id else { return }
            focus?.editUnsent = nil
            editUnsent(id)
        }
        .onChange(of: focus?.dropped.count) {
            guard let focus, !focus.dropped.isEmpty else { return }
            let items = focus.dropped
            focus.dropped = []
            attached.add(dropped: items, store: store)
            focusField()
        }
        .onChange(of: focus?.notice) { _, text in
            guard let text else { return }
            focus?.notice = nil
            app.notice = .init(text: text, symbol: "text.quote")
        }
        .onChange(of: app.composerQuote, initial: true) { _, q in
            guard takesCommands, let q, q.chat == bot.id else { return }
            app.composerQuote = nil
            // The files of this bot were open over the thread.
            panel = nil
            focus?.quote(q.quote)
        }
        // A message that could not go out came back into the field.
        .onChange(of: store.returnedDrafts) {
            if editing != nil { held = thread.draft } else if thread.draft != current { put(thread.draft) }
        }
        // Esc only counts as the second one right after the first.
        .task(id: escapeArmed) {
            guard escapeArmed != nil else { return }
            try? await Task.sleep(for: .seconds(3))
            if !Task.isCancelled { escapeArmed = nil }
        }
        .onChange(of: busy) { escapeArmed = nil }
        .task(id: answer?.id) {
            guard let answer else { return }
            await suggested.ask(answer, thread: thread, store: store) { current.isEmpty }
        }
    }

    /// Loading ahead, and what opens over the thread.
    private func dialogs(_ content: some View) -> some View {
        content
        .task(id: bot.id) {
            if !limited { await store.loadCommands(botId: bot.id) }
            // Look through the files early, so that "@" lists them at once.
            try? await Task.sleep(for: .seconds(1))
            loadFiles()
        }
        .fileImporter(isPresented: $showsFileImporter, allowedContentTypes: [.item], allowsMultipleSelection: true) { result in
            if case .success(let urls) = result { attached.add(urls, store: store) }
        }
        .sheet(item: $panel) { panel in panelView(panel) }
        #if os(iOS)
        .photosPicker(isPresented: $showsPhotos, selection: $photoItems, maxSelectionCount: 6, matching: .images)
        .onChange(of: photoItems) { _, items in
            for item in items { addPhoto(item) }
            photoItems = []
        }
        .fullScreenCover(isPresented: $showsVoice) { voiceView }
        .fullScreenCover(isPresented: $showsCamera) {
            CameraPicker { image in
                attached.add(store: store) {
                    let jpeg = await Task.detached { image.jpegData(compressionQuality: 0.85) }.value
                    guard let jpeg else { throw AcornError(code: "photo", message: "Couldn't keep that photo.", hint: "Take it again.") }
                    return (Self.photoName(), "image/jpeg", jpeg)
                }
            }
            .ignoresSafeArea()
        }
        #else
        .onChange(of: app.composerCaptureToken) { if takesCommands { capture(app.composerCaptureKind) } }
        .sheet(isPresented: $showsVoice) { voiceView.frame(minWidth: 520, minHeight: 560) }
        #endif
    }

    @ViewBuilder private var input: some View {
        #if os(macOS)
        macBox
        #else
        phoneBar
        #endif
    }

    private func menuView(_ menu: (trigger: ComposerTrigger, groups: [SuggestionGroup], rows: [Suggestion])) -> some View {
        SuggestionMenu(groups: menu.groups, highlighted: current(in: menu.rows)?.id, empty: builder.emptyText(for: menu.trigger),
                       maxHeight: menuMaxHeight, onChoose: choose, onHover: { highlighted = $0 })
            .clipShape(RoundedRectangle(cornerRadius: SuggestionMenu.radius, style: .continuous))
            .acornFloating(radius: SuggestionMenu.radius)
    }

    #if os(macOS)
    private var field: some View {
        ComposerTextView(text: $text, selection: $macSelection, isFocused: $macFocused, editor: editor,
                         font: .systemFont(ofSize: TextScale.points(14)), maxLines: 12,
                         onKey: handleKey,
                         onFiles: { attached.add($0, store: store) },
                         onImage: { attached.add(name: "Pasted Image.png", mime: "image/png", data: $0, store: store) },
                         onLongText: addPaste,
                         onDropTargeted: { focus?.dropOnField = $0 },
                         dictating: dictation.original, onUndoDictation: { dictation.discard(.shared) })
            .overlay(alignment: .topLeading) {
                if text.isEmpty {
                    HStack(spacing: 8) {
                        Text(placeholder)
                            .font(.acornMessage)
                            .foregroundStyle(AcornColor.inkTertiary)
                            .lineLimit(1)
                            .allowsHitTesting(false)
                        if let suggestion {
                            Button { accept(suggestion) } label: { KeyCap("tab").fixedSize() }
                                .buttonStyle(.plain)
                                .help("Use this suggestion (⇥): \(suggestion)")
                                .accessibilityIdentifier("composer.suggestion")
                        }
                    }
                    .accessibilityHidden(true)
                }
            }
            .accessibilityLabel(suggestion == nil ? placeholder : "Message \(bot.name)…")
            .accessibilityHint(suggestion.map { "Suggested: \($0). Press Tab to use it." } ?? "")
    }
    #else
    private var field: some View {
        TextField(suggestion == nil ? phonePlaceholder : "", text: $text, selection: $selection, axis: .vertical)
            .textFieldStyle(.plain)
            .font(.acornMessage)
            .lineLimit(1...10)
            .focused($focused)
            .accessibilityIdentifier("composer.text")
            .accessibilityLabel(suggestion.map { "Message. Suggested: \($0)" } ?? placeholder)
            // A placeholder has one line only; a suggestion must be readable before it is taken.
            .modifier(SuggestionBehind(text: suggestion) { focused = true })
    }

    /// When the only change is a new line typed in a list item, the edit
    /// that continues the list.
    static func listContinuation(_ old: String, _ new: String) -> ComposerEdit? {
        let a = old.utf16, b = new.utf16
        guard b.count == a.count + 1 else { return nil }
        let diff = ComposerEdit.between(old, new, selection: NSRange())
        guard diff.range.length == 0, diff.text == "\n" else { return nil }
        return ComposerEditing.newLine(in: old, selection: NSRange(location: diff.range.location, length: 0))
    }
    #endif

    @ViewBuilder private var voiceView: some View {
        if let voiceModeView {
            voiceModeView(VoiceModeContext(store: store, bot: bot, thread: thread, dismiss: { showsVoice = false }))
        }
    }

    @ViewBuilder private func panelView(_ panel: ComposerPanel) -> some View {
        switch panel {
        case .routine(let words):
            RoutineEditor(routine: nil, botId: bot.id, prefill: words)
        case .help:
            ComposerHelpSheet(bot: bot, builder: builder)
        case .markup(let file):
            ImageMarkupSheet(file: file) { name, mime, data in attached.replace(file, name: name, mime: mime, data: data, store: store) }
        #if os(macOS)
        case .screenAccess(let kind):
            ScreenAccessSheet(kind: kind) { capture(kind) } onReopen: {
                if editing != nil { endEdit(restore: true) }
                thread.draft = current
                store.saveDrafts()
                ScreenGrab.reopen()
            }
        #endif
        case .files:
            #if os(macOS)
            VStack(spacing: 0) {
                FilesView(root: .bot(fileBotId))
                Divider()
                HStack { Spacer(); Button("Done") { self.panel = nil }.buttonStyle(.acornSecondary(small: true)).keyboardShortcut(.cancelAction) }
                    .padding(.horizontal, 20).padding(.vertical, 12)
            }
            .frame(width: 680, height: 520)
            #else
            NavigationStack {
                FilesView(root: .bot(fileBotId))
                    .navigationBarTitleDisplayMode(.inline)
                    .toolbar { ToolbarItem(placement: .confirmationAction) { Button("Done") { self.panel = nil } } }
            }
            #endif
        }
    }

    // MARK: Mac layout

    #if os(macOS)
    private var macBox: some View {
        VStack(alignment: .leading, spacing: 8) {
            if showsFiles { fileRow }
            field
                .padding(.horizontal, 4)
                .padding(.top, 2)
            controls
        }
        .padding(10)
        .background {
            // A click anywhere in the box that is not a button puts the
            // cursor in the field, as in T3 Code or ChatGPT.
            Color.clear.contentShape(Rectangle()).onTapGesture { focusField() }
        }
        .acornFloating(radius: Radius.panel)
    }

    private var controls: some View {
        HStack(spacing: 6) {
            attachMenu
            if !limited {
                brainButton { BrainChipLabel(brain: shownBrain) }
                ContextRing(bot: bot)
            }
            Spacer(minLength: 4)
            if escapeArmed != nil, !text.isEmpty {
                Text("Esc again to stop").font(.acornCaption.weight(.medium)).foregroundStyle(AcornColor.rust).lineLimit(1).fixedSize()
            }
            if canBackground {
                Button(action: runInBackground) { Image(systemName: "square.stack.3d.up") }
                    .buttonStyle(.acornIcon(size: 30))
                    .help(AppAction.background.hint("Run in background. The chat stays free"))
                    .accessibilityLabel("Run in background")
                    .accessibilityIdentifier("composer.background")
                    .transition(.pop)
            }
            DictateButton(isOn: dictation.isOn, action: toggleDictation)
            if voiceModeView != nil && !limited {
                Button { showsVoice = true } label: { Image(systemName: "waveform") }
                    .buttonStyle(.acornIcon(size: 30))
                    .help(AppAction.voice.hint("Voice mode"))
                    .accessibilityLabel("Voice mode")
            }
            if busy && !canSend {
                Button(action: stop) {
                    Image(systemName: "stop.fill").font(.system(size: 11, weight: .bold))
                        .foregroundStyle(AcornColor.onInk)
                        .frame(width: textScaled(30), height: textScaled(30))
                        .background(AcornColor.ink, in: Circle())
                }
                .buttonStyle(.plain)
                .keyboardShortcut(AppAction.stop.combo?.keyboardShortcut)
                .help(AppAction.stop.hint("Stop"))
                .accessibilityLabel("Stop")
                .transition(.pop)
            } else {
                if busy && editing == nil && !inTask && side == nil && escapeArmed == nil {
                    // Both main actions, as the keys do them.
                    ViewThatFits(in: .horizontal) {
                        Text("\(sendKey.keys) \(primary.title) · \(sendKey.alternateKeys) \(alternate.title)")
                        Text("\(sendKey.alternateKeys) \(alternate.title)")
                        EmptyView()
                    }
                    .font(.acornMicro)
                    .foregroundStyle(AcornColor.inkTertiary)
                    .lineLimit(1)
                    .accessibilityHidden(true)
                    .transition(.opacity)
                }
                Button { send() } label: {
                    Image(systemName: sendSymbol).font(.system(size: 13, weight: .bold))
                        .foregroundStyle(AcornColor.onAccent)
                        .frame(width: textScaled(30), height: textScaled(30))
                        .background(canSend ? AcornColor.accent : AcornColor.inkTertiary.opacity(0.5), in: Circle())
                }
                .buttonStyle(.plain)
                .disabled(!canSend)
                .help(sendHelp)
                .accessibilityLabel(sendLabel)
                .accessibilityIdentifier("composer.send")
                .transition(.pop)
            }
        }
        .animation(Motion.quick, value: busy)
        .animation(Motion.quick, value: canBackground)
    }

    private var sendHelp: String {
        if editing != nil { return "Save the change (\(sendKey.keys))" }
        if inTask { return busy ? "The task reads it at once (\(sendKey.keys))" : "Send (\(sendKey.keys))" }
        guard busy else { return "Send (\(sendKey.keys))" }
        return "\(primary.title) (\(sendKey.keys)) · \(alternate.title) (\(sendKey.alternateKeys))"
    }

    #if os(macOS)
    /// Esc and ⌘Return pressed outside the field belong to the message field
    /// that takes the commands: the chat's, or an open task's.
    private func takeKeys() {
        guard takesCommands else { return }
        app.composerEscape = { escape() }
        app.composerHasDraft = { !current.isEmpty || attached.reading > 0 }
        app.composerSendFromComment = {
            guard focus?.isCommenting == true else { return false }
            send()
            return true
        }
    }
    #endif

    /// Takes a picture of a window or a part of the screen into the draft.
    private func capture(_ kind: ScreenGrab.Kind) {
        guard ScreenGrab.isAllowed else {
            panel = .screenAccess(kind)
            return
        }
        Task {
            do {
                guard let data = try await ScreenGrab.take(kind) else { return }
                attached.add(name: ScreenGrab.name(), mime: "image/png", data: data, store: store)
                NSApp.activate()
                focusField()
            } catch { self.error = AcornError.from(error) }
        }
    }

    /// Esc closes what is open, one thing for each press; with nothing left
    /// to close it asks for a second press and stops the bot. True when it
    /// did something.
    private func escape() -> Bool {
        if dictation.isOn {
            Task { await dictation.stop(.shared) }
            return true
        }
        if editing != nil {
            endEdit(restore: true)
            return true
        }
        if focus?.findOpen == true {
            withAnimation(Motion.exit) { focus?.closeFind() }
            return true
        }
        if focus?.quotes.isEmpty == false {
            withAnimation(Motion.gentle(Motion.exit)) { _ = focus?.quotes.popLast() }
            return true
        }
        if focus?.replyTo != nil {
            withAnimation(Motion.gentle(Motion.exit)) { focus?.replyTo = nil }
            return true
        }
        if busy {
            if escapeArmed == nil { escapeArmed = Date() } else {
                escapeArmed = nil
                stop()
            }
            return true
        }
        if suggestion != nil {
            suggested.dismiss()
            return true
        }
        return false
    }

    /// Return, Tab, the arrows and Escape work the menu while it is open.
    /// Otherwise: ↩ sends, ⇧↩ and ⌥↩ make a new line (⌥↩ does the other
    /// main action while the bot works), ⌘↩ sends too. With "⌘Return sends"
    /// ↩ makes a new line and ⌥⌘↩ does the other main action. ↑ in an empty field
    /// changes the last queued message or brings back the last one sent.
    /// True when the key was handled here; the text view does the rest.
    private func handleKey(_ key: ComposerKey) -> Bool {
        if let menu {
            switch key.name {
            case .up, .down:
                guard key.plain, !menu.rows.isEmpty else { break }
                let i = menu.rows.firstIndex { $0.id == current(in: menu.rows)?.id } ?? 0
                let next = min(max(i + (key.name == .down ? 1 : -1), 0), menu.rows.count - 1)
                highlighted = menu.rows[next].id
                return true
            case .escape:
                dismissed = dismissKey(menu.trigger)
                return true
            case .tab, .return:
                guard !key.shift, !key.option, !key.control else { break }
                if let row = current(in: menu.rows) {
                    choose(row)
                    return true
                }
                if key.name == .tab { return true }
            }
        }
        switch key.name {
        case .escape:
            return escape()
        case .up:
            guard key.plain else { return false }
            // ↑ in an empty field changes the last queued message.
            if text.isEmpty, attached.isEmpty, editing == nil, !limited, let last = thread.queued.last {
                beginEdit(last)
                return true
            }
            return recallSent(older: true)
        case .down:
            guard key.plain else { return false }
            return recallSent(older: false)
        case .tab:
            guard key.plain, let suggestion else { return false }
            accept(suggestion)
            return true
        case .return:
            if sendKey == .commandReturn && !key.command { return false }
            if key.shift || key.control { return false }
            if key.option {
                // While the bot works ⌥↩ does the other main action; else a new line.
                guard busy, editing == nil, !limited else { return false }
                send(alternate)
                return true
            }
            send()
            return true
        }
    }

    /// ↑ in an empty field (or on the first line of a message it brought
    /// back) shows the message sent before; ↓ goes forward again, and past
    /// the newest back to an empty field.
    private func recallSent(older: Bool) -> Bool {
        guard editing == nil, attached.isEmpty else { return false }
        let inRecall = recall.map { $0.text == text } ?? false
        guard text.isEmpty || inRecall else { return false }
        let history = sentMessages
        if older {
            guard editor.cursorOnFirstLine() else { return false }
            let i = (inRecall ? recall!.index : history.count) - 1
            guard history.indices.contains(i) else { return text.isEmpty ? false : true }
            show(history[i], index: i)
        } else {
            guard inRecall, editor.cursorOnLastLine() else { return false }
            let i = recall!.index + 1
            if history.indices.contains(i) {
                show(history[i], index: i)
            } else {
                recall = nil
                text = ""
                macSelection = NSRange(location: 0, length: 0)
            }
        }
        return true
    }

    private func show(_ message: String, index: Int) {
        recall = (index, message)
        text = message
        setCursor(text.endIndex)
    }
    #endif

    // MARK: iPhone layout

    #if os(iOS)
    /// After Telegram on iOS 26: a round attach button, the message field in
    /// a glass capsule, and a round button that is the microphone, send or
    /// stop. Each floats on its own over the thread.
    private var phoneBar: some View {
        FloatingGroup(spacing: 10) {
            HStack(alignment: .bottom, spacing: 8) {
                attachMenu
                VStack(alignment: .leading, spacing: 8) {
                    if showsFiles { fileRow }
                    // One line of text stands next to the buttons; more gets the
                    // whole width, with the buttons under it.
                    let tools = stacked ? AnyLayout(VStackLayout(alignment: .trailing, spacing: 8)) : AnyLayout(HStackLayout(alignment: .bottom, spacing: 8))
                    tools {
                        field
                            .padding(.vertical, 1)
                            .frame(maxWidth: .infinity, minHeight: textScaled(24), alignment: .leading)
                            .onGeometryChange(for: CGSize.self) { $0.size } action: { size in
                                if !stacked { fieldWidth = size.width }
                                // Until the field is empty again: with the whole width
                                // the text may fit one line, and would jump back and forth.
                                if size.height > textScaled(24) * 1.6, !text.isEmpty { manyLines = true }
                            }
                            .onChange(of: text.isEmpty) { _, empty in if empty { manyLines = false } }
                        HStack(alignment: .bottom, spacing: 8) {
                        if let suggestion {
                            Button("Use") { accept(suggestion) }
                                .buttonStyle(.plain)
                                .font(.acornCallout.weight(.semibold)).foregroundStyle(AcornColor.accent)
                                .frame(minWidth: textScaled(32), minHeight: textScaled(24)).contentShape(Rectangle())
                                .accessibilityLabel("Use the suggested message: \(suggestion)")
                                .accessibilityIdentifier("composer.suggestion")
                        }
                        if !limited { ContextRing(bot: bot) }
                        DictateButton(isOn: dictation.isOn, action: toggleDictation)
                        if !limited { brainButton {
                            HStack(spacing: 3) {
                                BrainSourceIcon(brain: shownBrain, size: 18)
                                if let level = BrainLevel(brain: shownBrain, models: store.models(for: shownBrain)), let index = level.index {
                                    LevelBars(level: index, count: level.values.count)
                                }
                            }
                            .frame(minWidth: textScaled(24), minHeight: textScaled(24))
                            .contentShape(Rectangle())
                        } }
                        }
                    }
                }
                .padding(.leading, 16).padding(.trailing, 10).padding(.vertical, 10)
                .frame(minHeight: textScaled(46))
                .acornFloating(radius: textScaled(46) / 2)
                primaryButton
            }
        }
        .animation(Motion.quick, value: hasText)
        .animation(Motion.quick, value: busy)
        .animation(Motion.quick, value: stacked)
    }

    private var stacked: Bool { manyLines || suggestion != nil }

    /// The placeholder where it fits; it has one line and was cut in the
    /// middle of the bot's name. The name is at the top of the chat as well.
    private var phonePlaceholder: String {
        let words = placeholder
        guard fieldWidth > 0, !stacked else { return words }
        let width = (words as NSString).size(withAttributes: [.font: UIFont.preferredFont(forTextStyle: .body)]).width
        guard width > fieldWidth, words.contains(bot.name) else { return words }
        return busy ? "Add a message…" : "Message…"
    }

    /// Send when there is something to send, stop while the bot works,
    /// else voice mode.
    @ViewBuilder private var primaryButton: some View {
        if canSend {
            Button { send() } label: {
                Image(systemName: sendSymbol).font(.system(size: 17, weight: .bold))
                    .foregroundStyle(AcornColor.onAccent)
                    .frame(width: textScaled(46), height: textScaled(46))
                    .acornFloating(in: Circle(), tint: AcornColor.accent)
                    .contentShape(Circle())
            }
            .buttonStyle(.plain)
            // For a keyboard on an iPad.
            .keyboardShortcut(.return, modifiers: .command)
            .accessibilityLabel(sendLabel)
            .accessibilityIdentifier("composer.send")
            // While the bot works, a long press offers the other actions.
            .contextMenu {
                if canBackground {
                    Button(action: runInBackground) { Label("Run in Background", systemImage: "square.stack.3d.up") }
                }
                if busy && editing == nil && !inTask && side == nil {
                    ForEach(BusyDelivery.allCases.filter { $0 != .steer || bot.status.canSteer }) { how in
                        Button { send(how) } label: { Label(how.title, systemImage: Self.symbol(for: how)) }
                    }
                }
            }
            .transition(.pop)
        } else if busy {
            Button(action: stop) {
                Image(systemName: "stop.fill").font(.system(size: 15, weight: .bold))
                    .foregroundStyle(AcornColor.ink)
                    .frame(width: textScaled(46), height: textScaled(46))
                    .acornFloating(in: Circle())
                    .contentShape(Circle())
            }
            .buttonStyle(.plain)
            .accessibilityLabel("Stop")
            .transition(.pop)
        } else if voiceModeView != nil && !limited {
            Button { showsVoice = true } label: {
                // The microphone in the field is dictation; this is a call.
                Image(systemName: "waveform").font(.system(size: 18, weight: .semibold))
                    .foregroundStyle(AcornColor.ink)
                    .frame(width: textScaled(46), height: textScaled(46))
                    .acornFloating(in: Circle())
                    .contentShape(Circle())
            }
            .buttonStyle(.plain)
            .accessibilityLabel("Voice mode")
            .accessibilityIdentifier("composer.voice")
            .transition(.pop)
        } else {
            Button { send() } label: {
                Image(systemName: "arrow.up").font(.system(size: 17, weight: .bold))
                    .foregroundStyle(AcornColor.inkTertiary)
                    .frame(width: textScaled(46), height: textScaled(46))
                    .acornFloating(in: Circle())
            }
            .buttonStyle(.plain)
            .disabled(true)
            .accessibilityLabel("Send")
            .accessibilityIdentifier("composer.send")
        }
    }
    #endif

    // MARK: Shared pieces

    static func symbol(for how: BusyDelivery) -> String {
        switch how {
        case .queue: "text.append"
        case .steer: "arrow.turn.down.right"
        case .now: "forward.end.fill"
        }
    }

    private var sendSymbol: String {
        if editing != nil { return "checkmark" }
        return busy ? Self.symbol(for: primary) : "arrow.up"
    }

    private var sendLabel: String {
        if editing != nil { return "Save the change" }
        guard busy else { return "Send" }
        switch primary {
        case .queue: return "Queue message"
        case .steer: return "Steer: send while it works"
        case .now: return "Send now"
        }
    }

    /// The brain that answers now: a stand-in while the bot's own is out.
    private var shownBrain: Brain { bot.fallbackNow?.brain ?? bot.brain }

    private func brainButton<Label: View>(@ViewBuilder label: () -> Label) -> some View {
        Button { showsPicker.toggle() } label: { label() }
            .buttonStyle(.plain)
            .help(bot.fallbackNow.map { StandInNote.words($0, bot: bot, store: store) } ?? AppAction.brain.hint("Choose the brain"))
            .accessibilityLabel("Brain: \(store.sourceName(for: shownBrain)) \(store.modelName(for: shownBrain) ?? "")")
            .accessibilityIdentifier("composer.brain")
            .popover(isPresented: $showsPicker, arrowEdge: .top) {
                VStack(alignment: .leading, spacing: 0) {
                    if bot.fallbackNow != nil {
                        StandInNote(bot: bot).padding(.horizontal, 14).padding(.top, 12).padding(.bottom, 4)
                    }
                    BrainPicker(current: bot.brain, botId: bot.id, proposed: proposedBrain, onSelect: { brain in switchBrain(brain) }, onClose: { showsPicker = false })
                }
                .onDisappear { proposedBrain = nil }
                .presentationCompactAdaptation(.sheet)
                .presentationDetents([.medium, .large])
            }
            .onChange(of: app.showsBrainPickerFor) { _, id in
                if id == bot.id { showsPicker = true; app.showsBrainPickerFor = nil }
            }
    }

    @ViewBuilder private var attachLabel: some View {
        #if os(macOS)
        Image(systemName: "plus").font(.system(size: 14, weight: .semibold)).foregroundStyle(AcornColor.inkSecondary)
            .frame(width: textScaled(28), height: textScaled(28))
            .background(AcornColor.control, in: Circle())
        #else
        Image(systemName: "plus").font(.system(size: 19, weight: .medium)).foregroundStyle(AcornColor.ink)
            .frame(width: textScaled(46), height: textScaled(46))
            .acornFloating(in: Circle())
            .contentShape(Circle())
        #endif
    }

    @ViewBuilder private var attachMenu: some View {
        #if os(macOS)
        Menu {
            Button("Choose Files…", systemImage: "doc") { showsFileImporter = true }
            Divider()
            Button("Capture a Window…", systemImage: "macwindow") { capture(.window) }
            Button("Capture Part of the Screen…", systemImage: "rectangle.dashed") { capture(.area) }
        } label: { attachLabel }
        .menuStyle(.button)
        .buttonStyle(.plain)
        .menuIndicator(.hidden)
        .fixedSize()
        .help("Add files or a screenshot")
        .accessibilityLabel("Add to the message")
        .accessibilityIdentifier("composer.add")
        #else
        Menu {
            if CameraPicker.isAvailable { Button("Take Photo…", systemImage: "camera") { takePhoto() } }
            Button("Photos…", systemImage: "photo") { showsPhotos = true }
            Button("Choose Files…", systemImage: "doc") { showsFileImporter = true }
            // The text field offers Paste for text only.
            if UIPasteboard.general.hasImages {
                Divider()
                Button("Paste Image", systemImage: "doc.on.clipboard") { pasteImages() }
            }
        } label: { attachLabel }
        .menuStyle(.button)
        .buttonStyle(.plain)
        .menuIndicator(.hidden)
        .fixedSize()
        .accessibilityLabel("Add to the message")
        .accessibilityIdentifier("composer.add")
        #endif
    }

    #if os(iOS)
    /// The pictures on the clipboard, as attachments: a screenshot keeps its
    /// own PNG, a copied photo its JPEG.
    private func pasteImages() {
        let board = UIPasteboard.general
        var added = 0
        for (i, item) in board.items.enumerated() {
            let name = board.numberOfItems > 1 ? "Pasted Image \(i + 1)" : "Pasted Image"
            if let png = item["public.png"] as? Data {
                attached.add(name: name + ".png", mime: "image/png", data: png, store: store)
            } else if let jpeg = item["public.jpeg"] as? Data {
                attached.add(name: name + ".jpg", mime: "image/jpeg", data: jpeg, store: store)
            } else if let image = item.values.lazy.compactMap({ $0 as? UIImage ?? ($0 as? Data).flatMap(UIImage.init(data:)) }).first,
                      let png = image.pngData() {
                attached.add(name: name + ".png", mime: "image/png", data: png, store: store)
            } else { continue }
            added += 1
        }
        if added == 0 { app.notice = .init(text: "No picture on the clipboard", symbol: "doc.on.clipboard") } else { Haptics.tap() }
        focusField()
    }
    #endif

    private var showsFiles: Bool { !attached.isEmpty || attached.reading > 0 }

    private var fileRow: some View {
        DraftFileRow(files: attached, onDraw: { panel = .markup($0) }, onText: putBack)
    }

    // MARK: Choosing from the menu

    /// Loads what a trigger lists, the first time it is typed.
    private func prepare(for trigger: ComposerTrigger?) {
        guard let trigger else { return }
        switch trigger.kind {
        case .command:
            if !limited { Task { await store.loadCommands(botId: bot.id) } }
        case .mention:
            if store.connections.isEmpty { Task { await store.refreshConnections() } }
            loadFiles()
        default:
            break
        }
    }

    private func loadFiles() {
        guard files.isEmpty, !filesLoading else { return }
        filesLoading = true
        let botId = fileBotId
        Task {
            let own = await store.indexedFiles(root: .bot(botId))
            let shared = await store.indexedFiles(root: .shared)
            // The bot's folder links to the shared one; list those files once, as shared.
            files = own.filter { !($0.path == "/shared" || $0.path.hasPrefix("/shared/")) }.map { IndexedFile(root: .bot(botId), entry: $0) }
                + shared.map { IndexedFile(root: .shared, entry: $0) }
            filesLoading = false
        }
    }

    /// Puts `insert` where the trigger is and the cursor after it.
    private func replace(_ range: Range<String.Index>, with insert: String) {
        var piece = insert
        // No double space when one follows already.
        if piece.hasSuffix(" "), range.upperBound < text.endIndex, text[range.upperBound] == " " { piece.removeLast() }
        let offset = text.distance(from: text.startIndex, to: range.lowerBound) + piece.count + (piece == insert ? 0 : 1)
        var t = text
        t.replaceSubrange(range, with: piece)
        text = t
        setCursor(t.index(t.startIndex, offsetBy: min(offset, t.count)))
        highlighted = nil
        focusField()
    }

    private func choose(_ item: Suggestion) {
        guard let t = trigger else { return }
        Haptics.selection()
        switch item.action {
        case .acorn(let c):
            if c.argumentHint != nil {
                replace(t.range, with: "/\(c.rawValue) ")
            } else {
                replace(t.range, with: "")
                text = text.trimmingCharacters(in: .whitespaces)
                clearSelection()
                run(c, args: "")
            }
        case .agent(let c):
            replace(t.range, with: "/\(c.name) ")
        case .skill(let name):
            replace(t.range, with: "$\(name) ")
        case .mention(let m):
            replace(t.range, with: m.token + " ")
            mentions.append(m)
        case .emoji(let e):
            replace(t.range, with: e + " ")
        case .brain(let brain):
            clear()
            propose(brain)
        case .effort(let value):
            clear()
            setEffort(value)
        case .routine(let words):
            clear()
            run(.routine, args: words)
        }
    }

    private func clear() {
        text = ""
        clearSelection()
        mentions = []
        highlighted = nil
        recall = nil
    }

    private func clearSelection() {
        #if os(macOS)
        macSelection = NSRange(location: (text as NSString).length, length: 0)
        #else
        selection = nil
        #endif
    }

    // MARK: Commands

    private func run(_ command: AcornCommand, args: String) {
        error = nil
        switch command {
        case .model:
            if !args.isEmpty, let brain = bestModel(args) { propose(brain) } else { showsPicker = true }
        case .effort:
            setEffort(args)
        case .background: break // see `send`
        case .side: app.askSide(bot, args)
        case .compact: app.compactSession(bot)
        case .fresh: app.freshSession(bot)
        case .voice:
            if voiceModeView != nil { showsVoice = true } else { fail("Voice mode isn't available in this app.") }
        case .dictate:
            toggleDictation()
        case .routine:
            panel = .routine(args)
        case .stop:
            if busy { stop() } else { app.notice = .init(text: "\(bot.name) isn't working on anything", symbol: "stop") }
        case .memory:
            app.botSettings = .init(botId: bot.id, section: .memory)
        case .files:
            panel = .files
        case .settings:
            app.botSettings = .init(botId: bot.id)
        case .attach:
            showsFileImporter = true
        case .new:
            app.showsNewBot = true
        case .help:
            panel = .help
        }
    }

    private func fail(_ message: String) {
        error = AcornError(code: "command", message: message)
        Haptics.error()
    }

    /// The one model that `/model words` names best, or nil when two are as good.
    private func bestModel(_ words: String) -> Brain? {
        let rows = builder.groups(for: ComposerTrigger(kind: .argument(command: "model"), query: words, range: words.startIndex..<words.endIndex))
            .flatMap(\.items).sorted { $0.score > $1.score }
        guard let first = rows.first, rows.dropFirst().first?.score != first.score, case .brain(let brain) = first.action else { return nil }
        return brain
    }

    /// `/effort` steps up; `/effort down` steps down; `/effort high` sets it.
    private func setEffort(_ words: String) {
        let models = store.models(for: bot.brain)
        guard let level = BrainLevel(brain: bot.brain, models: models) else {
            fail("\(store.modelName(for: bot.brain) ?? "This model") has no effort levels.")
            return
        }
        let w = words.trimmingCharacters(in: .whitespaces).lowercased()
        var next: Brain?
        switch w {
        case "", "up", "more", "+", "higher":
            next = BrainLevel.stepped(bot.brain, models: models, by: 1)
            if next == nil { app.notice = .init(text: "\(level.option.name) is at the top", symbol: "gauge.with.dots.needle.100percent") }
        case "down", "less", "-", "lower":
            next = BrainLevel.stepped(bot.brain, models: models, by: -1)
            if next == nil { app.notice = .init(text: "\(level.option.name) is at the bottom", symbol: "gauge.with.dots.needle.0percent") }
        default:
            let all = level.values + (level.automatic.map { [$0] } ?? [])
            let scored = all.compactMap { v in FuzzyMatch.score(w, any: [v, BrainPicker.optionLabel(v)]).map { (v, $0) } }.sorted { $0.1 > $1.1 }
            guard let value = scored.first?.0 else {
                fail("No level named “\(words)”. Try \(level.values.map { BrainPicker.optionLabel($0).lowercased() }.joined(separator: ", ")).")
                return
            }
            var b = bot.brain
            var o = b.options ?? [:]
            o[level.option.id] = value
            b.options = o
            next = b
        }
        guard let next else { return }
        if let l = BrainLevel(brain: next, models: models) {
            let label = l.index.map { BrainPicker.optionLabel(l.values[$0]) } ?? BrainPicker.optionLabel(l.automatic ?? "default")
            app.notice = .init(text: "\(l.option.name): \(label)", symbol: "gauge.with.dots.needle.50percent")
        }
        switchBrain(next)
    }

    // MARK: Actions

    /// Sends the field. `how` overrides the Enter setting while the bot works.
    private func send(_ how: BusyDelivery? = nil) {
        if dictation.isOn {
            // The user sends while they dictate: first the last words.
            Task {
                await dictation.stop(.shared)
                send(how)
            }
            return
        }
        if editing != nil {
            saveEdit()
            return
        }
        // Acorn's own commands run here; anything else starting with "/" goes to the agent.
        if let (name, args) = ComposerTokens.slashCommand(in: text), let command = AcornCommand.named(name) {
            if command == .background, !limited {
                guard !args.isEmpty else { return fail("Write what to do after /background.") }
                return startTask(args)
            }
            clear()
            if !limited || builder.isAvailable(command) || command == .stop { run(command, args: args) }
            else { fail("/\(command.rawValue) works in a bot's own chat, not \(inTask ? "in a task" : side != nil ? "on the side" : "in a group").") }
            return
        }
        guard canSend else { return }
        var message = current
        message.mentions = ComposerTokens.activeMentions(mentions, in: text)
        let deliver = busy ? (how ?? primary).effective(canSteer: bot.status.canSteer) : .queue
        reset()
        error = nil
        Haptics.tap()
        // From here the outbox has it: shown at once, kept on this device
        // until the server took it.
        thread.post(message, deliver: deliver)
    }

    // MARK: The whole draft

    /// Fills the field.
    private func put(_ d: MessageDraft) {
        #if os(iOS)
        puttingBack = text != d.text
        #endif
        text = d.text
        mentions = d.mentions
        attached.set(d.files, store: store)
        focus?.replyTo = d.replyTo
        focus?.quotes = d.quotes
        setCursor(text.endIndex)
    }

    /// Empties it. The files stay on the device: a message has them now.
    private func reset() {
        clear()
        attached.handOver()
        focus?.replyTo = nil
        focus?.quotes = []
    }

    /// Takes a message that was not sent back into the field.
    private func editUnsent(_ id: String) {
        guard let d = store.outbox.take(id) else {
            app.notice = .init(text: "Too late to change it: it is being sent", symbol: "paperplane.fill")
            return
        }
        // What the field held stays, below the message.
        if editing != nil { endEdit(restore: true) }
        put(d.adding(current))
        focusField()
    }

    private func accept(_ suggestion: String) {
        Haptics.selection()
        text = suggestion
        setCursor(text.endIndex)
        focusField()
    }

    // MARK: Long pastes

    /// A long text becomes a file; its chip can make it text again.
    private func addPaste(_ pasted: String) {
        attached.add(name: LongPaste.name(taken: attached.list.map(\.name)), mime: "text/plain", data: Data(pasted.utf8), pasted: true, store: store)
    }

    private func putBack(_ f: DraftFile) {
        guard let data = store.outbox.data(of: f) else { return }
        #if os(iOS)
        puttingBack = true
        #endif
        let at = cursor ?? text.endIndex
        let pasted = String(decoding: data, as: UTF8.self)
        let end = text.distance(from: text.startIndex, to: at) + pasted.count
        text.insert(contentsOf: pasted, at: at)
        setCursor(text.index(text.startIndex, offsetBy: min(end, text.count)))
        attached.remove(f, store: store)
        focusField()
    }

    // MARK: Dictation

    /// Starts to write down what the user says, at the cursor, or stops.
    private func toggleDictation() {
        if dictation.isOn {
            Task { await dictation.stop(.shared) }
            return
        }
        error = nil
        let at = cursor.map { text.utf16.distance(from: text.utf16.startIndex, to: $0) }
        dictation.start(text: text, cursor: at, center: .shared, store: store) { new, cursor in
            text = new
            let u = text.utf16
            if let i = u.index(u.startIndex, offsetBy: cursor, limitedBy: u.endIndex), let c = String.Index(i, within: text) { setCursor(c) }
        }
        #if os(macOS)
        focusField() // esc stops, Return sends
        #endif
    }

    // MARK: Run in background

    /// Starts what the field holds as a task. The chat stays free.
    private func runInBackground() {
        guard canBackground else { return }
        var words = text.trimmingCharacters(in: .whitespacesAndNewlines)
        if let (name, args) = ComposerTokens.slashCommand(in: words), AcornCommand.named(name) == .background { words = args }
        startTask(words)
    }

    private func startTask(_ prompt: String) {
        guard store.tasksSupported else { return fail("Your server is older than this app. Update it to run tasks in the background.") }
        guard !prompt.isEmpty else { return fail("Write what the task should do.") }
        guard attached.reading == 0 else { return }
        let whole = current, tagged = ComposerTokens.activeMentions(mentions, in: prompt)
        reset()
        error = nil
        Haptics.tap()
        if whole.files.contains(where: { store.outbox.ref(of: $0) == nil }) {
            app.notice = .init(text: "The task starts when the files are uploaded", symbol: "square.stack.3d.up")
        }
        Task {
            do {
                let quoted = whole.quotedText
                // The server names a task after its prompt; the quotes are not part of the name.
                let title = quoted.isEmpty ? nil : String(prompt.split(whereSeparator: \.isNewline).joined(separator: " ").prefix(80))
                _ = try await store.outbox.startTask(botId: bot.id, threadId: thread.threadId, prompt: prompt + quoted, title: title, mentions: tagged, files: whole.files)
            } catch {
                self.error = AcornError.from(error)
                // Nothing is lost: back into the field, above what was typed since.
                put(whole.adding(current))
                Haptics.error()
            }
        }
    }

    // MARK: Editing a queued message

    /// Puts a queued message in the field to change it. What the field held
    /// comes back afterwards.
    private func beginEdit(_ item: Item) {
        guard case .userMessage(let d) = item.payload else { return }
        if editing == nil { held = current }
        error = nil
        // First, so that the change to the text is not taken for the draft.
        editing = item
        put(MessageDraft(text: item.text ?? "", mentions: d.mentions, files: d.attachments.map(DraftFile.init), replyTo: d.replyTo,
                         quotes: d.quotes.map(DraftQuote.init)))
        focusField()
    }

    private func endEdit(restore: Bool) {
        // Files added for the change and not saved are not needed anymore.
        store.outbox.discard(attached.list)
        if restore, let held { put(held) } else { reset() }
        editing = nil
        held = nil
    }

    /// Saves the change. The field keeps the text until the server took it.
    private func saveEdit() {
        guard let item = editing, canSend else { return }
        let d = current
        let body = text.trimmingCharacters(in: .whitespacesAndNewlines)
        let tagged = ComposerTokens.activeMentions(mentions, in: body)
        error = nil
        Haptics.tap()
        Task {
            do {
                var refs: [AttachmentRef] = []
                for f in d.files { refs.append(try await store.outbox.upload(f)) }
                try await thread.editQueued(item.id, text: body, attachments: refs, mentions: tagged, replyTo: d.replyTo, quotes: d.quotes.map(\.quote))
                if editing?.id == item.id { endEdit(restore: true) }
            } catch {
                let e = AcornError.from(error)
                if e.code == "not_queued" {
                    editing = nil
                    held = nil
                    self.error = AcornError(code: e.code, message: "Too late to change that message: \(bot.name) already started on it.",
                                            hint: "Your text is still here. Send it as a new message, or clear it.")
                } else {
                    self.error = e
                }
                Haptics.error()
            }
        }
    }

    private func stop() {
        Haptics.soft()
        Task {
            do { try await thread.cancelTurn() } catch { self.error = AcornError.from(error) }
        }
    }

    /// Switches at once, or opens the picker with the question what may get lost.
    private func propose(_ brain: Brain) {
        guard !brain.sameSource(as: bot.brain) else { return switchBrain(brain) }
        Task {
            do {
                if try await store.previewSwitch(botId: bot.id, to: brain)?.losesContext == true {
                    proposedBrain = brain
                    showsPicker = true
                } else { switchBrain(brain) }
            } catch { self.error = AcornError.from(error) }
        }
    }

    private func switchBrain(_ brain: Brain) {
        guard brain != bot.brain else { return }
        Task {
            do { try await store.switchBrain(botId: bot.id, to: brain) } catch { self.error = AcornError.from(error) }
        }
    }

    #if os(iOS)
    private static func photoName() -> String { "Photo-\(Int(Date().timeIntervalSince1970)).jpg" }

    private func addPhoto(_ item: PhotosPickerItem) {
        attached.add(store: store) {
            guard let data = try await item.loadTransferable(type: Data.self) else {
                throw AcornError(code: "photo", message: "Couldn't read that photo.", hint: "If it is still in iCloud, open it in Photos first.")
            }
            let jpeg = await Task.detached { UIImage(data: data)?.jpegData(compressionQuality: 0.85) ?? data }.value
            return (Self.photoName(), "image/jpeg", jpeg)
        }
    }

    private func takePhoto() {
        Task {
            if await CameraPicker.allowed() { showsCamera = true } else {
                error = .cameraDenied
                Haptics.error()
            }
        }
    }
    #endif
}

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
    /// Set in a group's thread: its queue can only be removed from.
    @Environment(\.threadGroup) private var group
    /// The row a dragged message would land on.
    @State private var dropTarget: String?

    /// A task takes its messages by itself.
    @Environment(\.threadTask) private var task
    @Environment(\.threadSide) private var side

    private var canChange: Bool { group == nil && task == nil && side == nil }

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
                    .dropDestination(for: String.self) { ids, _ in
                        guard canChange, let id = ids.first, id != item.id, queued.contains(where: { $0.id == id }) else { return false }
                        move(id, to: index)
                        return true
                    } isTargeted: { on in
                        if on { dropTarget = item.id } else if dropTarget == item.id { dropTarget = nil }
                    }
                    .transition(.opacity)
            }
        }
        .animation(Motion.gentle(Motion.standard), value: queued.map(\.id))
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
            Image(systemName: "line.3.horizontal")
                .font(.system(size: 10, weight: .semibold))
                .foregroundStyle(AcornColor.inkTertiary)
                .frame(width: textScaled(14))
                .help("Drag to change the order")
                .accessibilityHidden(true)
                .opacity(canChange ? 1 : 0)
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
        .draggable(item.id) {
            Text(summary(item)).font(.acornCallout).lineLimit(1).padding(.horizontal, 10).padding(.vertical, 6)
                .acornSurface(AcornColor.raised, radius: Radius.m)
        }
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
                    iconButton("arrow.turn.down.right", help: AppAction.steerQueued.hint("Steer: give it to \(bot.name) now, without stopping"),
                               label: "Steer") { steer(item) }
                }
                iconButton("forward.end.fill", help: "Send now: stop the current turn and run this next", label: "Send now") { sendNow(item) }
                iconButton("pencil", help: "Edit (↑ in the empty message field)", label: "Edit") { onEdit(item) }
            }
            iconButton("xmark", help: "Remove", label: "Remove") { remove(item) }
        }
        #else
        HStack(spacing: 2) {
            if canChange && bot.status.canSteer {
                iconButton("arrow.turn.down.right", help: "Steer", label: "Steer") { steer(item) }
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
            return "Attachment: \(first.name)"
        }
        return "Message"
    }

    private func steer(_ item: Item) {
        Haptics.tap()
        Task {
            do {
                if try await thread.steerQueued(item.id) == false {
                    app.notice = .init(text: "The turn had ended. It runs next", symbol: "text.append")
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
            Button(action: onClose) {
                Image(systemName: "xmark").font(.system(size: 10, weight: .bold)).foregroundStyle(AcornColor.inkTertiary)
                    .frame(width: 22, height: 22).contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            .help("Don't change it (esc)")
            .accessibilityLabel("Cancel the edit")
        }
        .padding(.horizontal, 10).padding(.vertical, 6)
        .accessibilityIdentifier("edit-queued-bar")
    }
}

extension BusyDelivery {
    /// What the choice does, for Settings.
    static func note(_ how: BusyDelivery) -> String {
        switch how {
        case .queue: "The message waits until the bot is done."
        case .steer: "The bot reads the message at its next step, without stopping. Bots that cannot do this queue it."
        case .now: "The bot stops and answers the message at once."
        }
    }
}

#if os(iOS)
/// The suggested message in grey where the text will be, in full.
private struct SuggestionBehind: ViewModifier {
    var text: String?
    /// A press on its second line starts typing too.
    var onTap: () -> Void
    func body(content: Content) -> some View {
        ZStack(alignment: .topLeading) {
            if let text {
                Text(text).font(.acornMessage).foregroundStyle(AcornColor.inkTertiary)
                    .lineLimit(4).multilineTextAlignment(.leading)
                    .fixedSize(horizontal: false, vertical: true)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .contentShape(Rectangle()).onTapGesture(perform: onTap)
                    .accessibilityHidden(true)
            }
            content
        }
    }
}
#endif
