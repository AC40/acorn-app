import SwiftUI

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

/// What the message field holds and what its keys, buttons and commands do.
/// `Composer` draws it.
@MainActor
@Observable
final class ComposerModel {
    /// What changes around the field while it is open.
    struct Surroundings: Equatable {
        var bot: Bot
        var kind: ThreadKind
        /// This app has a voice mode.
        var hasVoiceMode: Bool
        /// What Enter does while the bot works (Settings, per device).
        var busyEnter: BusyDelivery
        var sendKey: SendKey
        /// Suggest the next message (Settings, per device).
        var suggests: Bool
    }

    /// A queued message in the field, and what the field held before (it
    /// comes back after the edit).
    struct QueuedEdit {
        var item: Item
        var held: MessageDraft
    }

    /// The round button at the end of the field.
    enum MainAction { case send, stop, call }

    /// The suggestion menu while it is open.
    struct Menu {
        var trigger: ComposerTrigger
        var groups: [SuggestionGroup]
        var rows: [Suggestion]
    }

    var around: Surroundings
    @ObservationIgnored let store: AcornStore
    @ObservationIgnored let app: AppModel
    /// Holds the reply and the quotes of the message.
    @ObservationIgnored let focus: ThreadFocus

    var text = ""
    /// What the user tagged with `@`; dropped when its text is deleted.
    private(set) var mentions: [Mention] = []
    let attached = DraftFiles()
    var error: AcornError?
    private(set) var edit: QueuedEdit?
    /// Esc was pressed once while the bot works; a second one stops it.
    var escapeArmed: Date?
    let dictation = ComposerDictation()
    let suggested = SuggestedMessage()

    var panel: ComposerPanel?
    var showsPicker = false
    /// A brain from the menu or `/model` that the picker must ask about.
    var proposedBrain: Brain?
    var showsFileImporter = false
    var showsVoice = false
    /// Calls are not set up yet: what is missing.
    var preparesCall = false

    /// The menu row the arrow keys or the pointer are on (nil: the first).
    var highlighted: String?
    /// The trigger the reader closed with Escape; the menu stays closed until it changes.
    private var dismissed: String?
    private var files: [IndexedFile] = []
    private var filesLoading = false

    #if os(macOS)
    @ObservationIgnored let editor = ComposerEditor()
    /// UTF-16, as the text view reports it.
    var selection = NSRange(location: 0, length: 0)
    /// The sent message ↑ brought back last, and where it is in the list. It
    /// counts while the field still holds it.
    private var recall: (index: Int, text: String)?
    #else
    var selection: TextSelection?
    /// The text changes from a draft that comes back, not from a paste.
    @ObservationIgnored private var puttingBack = false
    #endif

    init(_ around: Surroundings, focus: ThreadFocus, store: AcornStore, app: AppModel) {
        self.around = around
        self.focus = focus
        self.store = store
        self.app = app
        attached.onError = { [weak self] e in
            self?.error = e
            Haptics.error()
        }
    }

    var bot: Bot { around.bot }
    var kind: ThreadKind { around.kind }
    /// A side question gets its thread with the first message, so this can change.
    var thread: ThreadStore { store.thread(for: bot) }

    /// Everything in the field.
    var current: MessageDraft {
        MessageDraft(text: text, mentions: mentions, files: attached.list, replyTo: focus.draft.replyTo, quotes: focus.draft.quotes)
    }

    var busy: Bool { bot.status.state.isBusy }
    /// Files may still be on their way to the server: the message waits for
    /// them, the user does not.
    var canSend: Bool { current.canSend && attached.reading == 0 }
    /// Something the user would miss.
    var hasDraft: Bool { !current.isEmpty || attached.reading > 0 }

    /// Enter's action while the bot works; a steer the brain cannot take is a queue.
    var primary: BusyDelivery {
        switch kind {
        case .chat: around.busyEnter.effective(canSteer: bot.status.canSteer)
        // A message to a task goes to its work at once.
        case .task: bot.status.canSteer ? .steer : .now
        case .group, .side: .queue
        }
    }
    /// The other main action (⌥↩ on the Mac). Only a chat has one.
    var alternate: BusyDelivery? { kind.isChat ? primary.alternate(canSteer: bot.status.canSteer) : nil }

    private var canCall: Bool { around.hasVoiceMode && kind.isChat && store.has(.voice) }
    /// With nothing to send the button starts a call, where the bot takes one.
    var mainAction: MainAction {
        if canSend { return .send }
        if busy { return .stop }
        return canCall && edit == nil && attached.reading == 0 ? .call : .send
    }

    /// The answer a suggestion would follow, nil when none is wanted.
    var answer: Item? {
        guard around.suggests, !busy, kind.isChat, edit == nil else { return nil }
        return SuggestedMessage.answer(in: thread)
    }
    /// The suggested next message, while the field is empty.
    var suggestion: String? {
        guard current.isEmpty, attached.reading == 0, !dictation.isOn else { return nil }
        return suggested.text(for: answer?.id)
    }

    var placeholder: String {
        if edit != nil { return String(localized: "Change the queued message…") }
        if escapeArmed != nil { return String(localized: "Esc again to stop \(bot.name)") }
        if case .task = kind { return busy ? String(localized: "Change what the task does…") : String(localized: "Ask for more…") }
        if let suggestion { return suggestion }
        if case .side = kind { return busy ? String(localized: "Ask more. It is read next…") : String(localized: "Ask \(bot.name) on the side…") }
        guard busy else { return String(localized: "Message \(bot.name)…") }
        switch primary {
        case .queue: return kind.isChat ? String(localized: "Message \(bot.name)…") : String(localized: "Queue a message for \(bot.name)…")
        case .steer: return String(localized: "Tell \(bot.name) while it works…")
        case .now: return String(localized: "Message \(bot.name) now…")
        }
    }

    // MARK: The cursor

    /// The cursor, when the field reports one that belongs to the text.
    private var cursor: String.Index? {
        #if os(macOS)
        return index(utf16: NSMaxRange(selection))
        #else
        guard let selection, case .selection(let range) = selection.indices,
              let i = String.Index(range.upperBound, within: text), i <= text.endIndex else { return nil }
        return i
        #endif
    }

    private func index(utf16 offset: Int) -> String.Index? {
        let u = text.utf16
        return u.index(u.startIndex, offsetBy: offset, limitedBy: u.endIndex).flatMap { String.Index($0, within: text) }
    }

    /// Gives the field the keyboard (once it is on screen).
    func focusField() {
        #if os(macOS)
        editor.focus()
        #else
        focus.draft.takeKeyboard()
        #endif
    }

    /// Puts the cursor at `index` in the text (set the text first).
    private func setCursor(_ index: String.Index) {
        #if os(macOS)
        selection = NSRange(location: text.utf16.distance(from: text.utf16.startIndex, to: index), length: 0)
        #else
        Task { selection = TextSelection(insertionPoint: index) }
        #endif
    }

    private func clearSelection() {
        #if os(macOS)
        setCursor(text.endIndex)
        #else
        selection = nil
        #endif
    }

    // MARK: Typing

    func textChanged(from old: String, to new: String) {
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
            if let i = index(utf16: edit.selection.location) { setCursor(i) }
            return
        }
        #endif
        dictation.textChanged(to: new, center: .shared)
        // ":smile:" typed to the end becomes the emoji.
        if new.count == old.count + 1, let cursor, let done = ComposerTokens.finishedEmoji(in: new, cursor: cursor) {
            replace(done.range, with: done.emoji)
            return
        }
        let kept = ComposerTokens.activeMentions(mentions, in: new)
        if kept.count != mentions.count { mentions = kept }
    }

    #if os(iOS)
    /// When the only change is a new line typed in a list item, the edit
    /// that continues the list.
    private static func listContinuation(_ old: String, _ new: String) -> ComposerEdit? {
        guard new.utf16.count == old.utf16.count + 1 else { return nil }
        let diff = ComposerEdit.between(old, new, selection: NSRange())
        guard diff.range.length == 0, diff.text == "\n" else { return nil }
        return ComposerEditing.newLine(in: old, selection: NSRange(location: diff.range.location, length: 0))
    }
    #endif

    /// Letters typed before the field had the keyboard.
    func takeTypeAhead() {
        guard !app.composerTypeAhead.isEmpty else { return }
        text += app.composerTypeAhead
        app.composerTypeAhead = ""
        // The cursor after what was typed (focusing would select it all).
        setCursor(text.endIndex)
    }

    func accept(_ suggestion: String) {
        Haptics.selection()
        text = suggestion
        setCursor(text.endIndex)
        focusField()
    }

    /// Puts `insert` in the place of `range` and the cursor after it.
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

    /// A long text becomes a file; its chip can make it text again.
    func addPaste(_ pasted: String) {
        attached.add(name: LongPaste.name(taken: attached.list.map(\.name)), mime: "text/plain", data: Data(pasted.utf8), pasted: true, store: store)
    }

    func putBack(_ f: DraftFile) {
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

    /// Starts to write down what the user says, at the cursor, or stops.
    func toggleDictation() {
        if dictation.isOn {
            Task { await dictation.stop(.shared) }
            return
        }
        error = nil
        let at = cursor.map { text.utf16.distance(from: text.utf16.startIndex, to: $0) }
        dictation.start(text: text, cursor: at, center: .shared, store: store) { [weak self] new, cursor in
            guard let self else { return }
            text = new
            if let i = index(utf16: cursor) { setCursor(i) }
        }
        #if os(macOS)
        focusField() // esc stops, Return sends
        #endif
    }

    // MARK: The menu

    var builder: SuggestionBuilder {
        SuggestionBuilder(store: store, bot: bot, voiceAvailable: around.hasVoiceMode && kind.isChat, files: files, kind: kind)
    }

    var trigger: ComposerTrigger? { ComposerTokens.trigger(in: text, cursor: cursor) }

    private func dismissKey(_ t: ComposerTrigger) -> String { t.key + "\(text.distance(from: text.startIndex, to: t.range.lowerBound))" }

    var menu: Menu? {
        let builder = builder
        guard let t = trigger, dismissed != dismissKey(t), builder.shows(t) else { return nil }
        let groups = builder.groups(for: t)
        return Menu(trigger: t, groups: groups, rows: groups.flatMap(\.items))
    }

    /// The row Return takes: the one the arrows chose, else the current
    /// model or level when nothing is typed, else the first.
    func chosen(in menu: Menu) -> Suggestion? {
        menu.rows.first { $0.id == highlighted }
            ?? (menu.trigger.query.isEmpty ? menu.rows.first(where: \.isCurrent) : nil)
            ?? menu.rows.first
    }

    /// The trigger is another one, or gone.
    func triggerChanged() {
        guard let trigger else { dismissed = nil; return }
        // Load what it lists, the first time it is typed.
        switch trigger.kind {
        case .command:
            if kind.isChat { Task { await store.loadCommands(botId: bot.id) } }
        case .mention:
            if store.connections.isEmpty { Task { await store.refreshConnections() } }
            loadFiles()
        default:
            break
        }
    }

    /// Loads what the menu lists, before it is asked for.
    func prepare() async {
        if kind.isChat { await store.loadCommands(botId: bot.id) }
        // Not for a chat that is only passed by.
        guard (try? await Task.sleep(for: .seconds(1))) != nil else { return }
        loadFiles()
    }

    /// Whose files `@` lists: the bot's, in a group the lead's.
    var filesBotId: String {
        switch kind {
        case .chat: bot.id
        case .group(let group): group.memberIds.first ?? bot.id
        case .task(let task): task.workerId
        case .side(let side): side.botId
        }
    }

    private func loadFiles() {
        guard files.isEmpty, !filesLoading else { return }
        filesLoading = true
        let botId = filesBotId
        Task {
            let own = await store.indexedFiles(root: .bot(botId))
            let shared = await store.indexedFiles(root: .shared)
            // The bot's folder links to the shared one; list those files once, as shared.
            files = own.filter { !($0.path == "/shared" || $0.path.hasPrefix("/shared/")) }.map { IndexedFile(root: .bot(botId), entry: $0) }
                + shared.map { IndexedFile(root: .shared, entry: $0) }
            filesLoading = false
        }
    }

    func choose(_ item: Suggestion) {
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
                run(c)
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

    // MARK: Commands

    /// A command typed with its slash. The field keeps what the command does
    /// not take: the words after `/stop`, or all of it when it is refused.
    private func runTyped(_ command: AcornCommand, args: String) {
        // Without work `/stop` is not in the menu, but it has an answer.
        guard kind.isChat || command == .stop || builder.isAvailable(command) else {
            fail(String(localized: "/\(command.rawValue) works in a bot's own chat, not \(kind.place)."))
            return
        }
        let typed = text, tagged = mentions
        clear()
        if command.argumentHint == nil, !args.isEmpty { fill(args, tagged) }
        if !run(command, args: args) { fill(typed, tagged) }
    }

    /// False when it cannot do what was asked; the error says why.
    @discardableResult
    private func run(_ command: AcornCommand, args: String = "") -> Bool {
        error = nil
        switch command {
        case .model:
            if !args.isEmpty, let brain = builder.bestModel(args) { propose(brain) } else { showsPicker = true }
        case .effort: return setEffort(args)
        case .side: app.askSide(bot, args)
        case .compact: app.compactSession(bot)
        case .fresh: app.freshSession(bot)
        case .voice:
            guard canCall else { return fail(String(localized: "Voice mode isn't available in this app.")) }
            call()
        case .dictate: toggleDictation()
        case .routine: panel = .routine(args)
        case .stop:
            if busy { stop() } else { app.notice = .init(text: String(localized: "\(bot.name) isn't working on anything"), symbol: "stop") }
        case .memory: app.botSettings = .init(botId: bot.id, section: .memory)
        case .files: panel = .files
        case .settings: app.botSettings = .init(botId: bot.id)
        case .attach: showsFileImporter = true
        case .new: app.showsNewBot = true
        case .help: panel = .help
        }
        return true
    }

    @discardableResult
    private func fail(_ message: String) -> Bool {
        error = AcornError(code: "command", message: message)
        Haptics.error()
        return false
    }

    /// `/effort` steps up; `/effort down` steps down; `/effort high` sets it.
    @discardableResult
    private func setEffort(_ words: String) -> Bool {
        let models = store.models(for: bot.brain)
        guard let level = BrainLevel(brain: bot.brain, models: models) else {
            return fail(String(localized: "\(store.modelName(for: bot.brain) ?? String(localized: "This model")) has no effort levels."))
        }
        let w = words.trimmingCharacters(in: .whitespaces).lowercased()
        let next: Brain
        switch w {
        case "", "up", "more", "+", "higher":
            guard let up = BrainLevel.stepped(bot.brain, models: models, by: 1) else {
                app.notice = .init(text: String(localized: "\(level.option.name) is at the top"), symbol: "gauge.with.dots.needle.100percent")
                return true
            }
            next = up
        case "down", "less", "-", "lower":
            guard let down = BrainLevel.stepped(bot.brain, models: models, by: -1) else {
                app.notice = .init(text: String(localized: "\(level.option.name) is at the bottom"), symbol: "gauge.with.dots.needle.0percent")
                return true
            }
            next = down
        default:
            let all = level.values + (level.automatic.map { [$0] } ?? [])
            let scored = all.compactMap { v in FuzzyMatch.score(w, any: [v, ModelOption.label(v)]).map { (v, $0) } }.sorted { $0.1 > $1.1 }
            guard let value = scored.first?.0 else {
                return fail(String(localized: "No level named “\(words)”. Try \(level.values.map { ModelOption.label($0).lowercased() }.joined(separator: ", "))."))
            }
            next = bot.brain.setting(level.option.id, to: value)
        }
        if let l = BrainLevel(brain: next, models: models) {
            let label = ModelOption.label(l.index.map { l.values[$0] } ?? l.automatic ?? "default")
            app.notice = .init(text: "\(l.option.name): \(label)", symbol: "gauge.with.dots.needle.50percent")
        }
        switchBrain(next)
        return true
    }

    /// Switches at once, or opens the picker with the question what may get lost.
    private func propose(_ brain: Brain) {
        guard !brain.sameSource(as: bot.brain) else { return switchBrain(brain) }
        attempt { [self] in
            if try await store.previewSwitch(botId: bot.id, to: brain).losesContext {
                proposedBrain = brain
                showsPicker = true
            } else { switchBrain(brain) }
        }
    }

    func switchBrain(_ brain: Brain) {
        guard brain != bot.brain else { return }
        attempt { [self] in _ = try await store.switchBrain(botId: bot.id, to: brain) }
    }

    /// Starts a call, or shows what is missing for one. What the server said
    /// last decides at once; when it said nothing yet, it is asked first.
    private func call() {
        let center = SpeechCenter.shared
        Task {
            let known = center.status(store)
            let state = known == .ready ? known : await center.loadInfo(store)?.status.state
            // Without an answer the call itself says what is wrong.
            if state == nil || state == .ready { showsVoice = true } else { preparesCall = true }
            if known == .ready { await center.loadInfo(store) }
        }
    }

    /// Voice mode from the menu or its key.
    func callIfPossible() { if canCall { call() } }

    private func stop() {
        Haptics.soft()
        attempt { [self] in try await thread.cancelTurn() }
    }

    /// Runs something on the server; a failure shows above the field.
    private func attempt(_ work: @escaping () async throws -> Void) {
        Task { do { try await work() } catch { self.error = AcornError.from(error) } }
    }

    // MARK: Sending

    func perform(_ action: MainAction) {
        switch action {
        case .send: send()
        case .stop: stop()
        case .call: call()
        }
    }

    /// Sends the field. `how` overrides the Enter setting while the bot works.
    func send(_ how: BusyDelivery? = nil) {
        if dictation.isOn {
            // The user sends while they dictate: first the last words.
            Task {
                await dictation.stop(.shared)
                send(how)
            }
            return
        }
        if edit != nil { return saveEdit() }
        // Acorn's own commands run here; anything else starting with "/" goes to the agent.
        if let (name, args) = ComposerTokens.slashCommand(in: text), let command = AcornCommand.named(name) {
            return runTyped(command, args: args)
        }
        guard canSend else { return }
        var message = current
        message.mentions = ComposerTokens.activeMentions(mentions, in: text)
        let deliver = busy ? (how ?? primary).effective(canSteer: bot.status.canSteer) : .queue
        do {
            // From here the outbox has it: shown at once, kept on this device
            // until the server took it.
            try thread.post(message, deliver: deliver)
        } catch {
            self.error = AcornError.from(error)
            Haptics.error()
            return
        }
        clear()
        // The files stay on the device: the message has them now.
        attached.handOver()
        focus.draft.clear()
        error = nil
        Haptics.tap()
    }

    // MARK: The whole draft

    private func fill(_ words: String, _ tagged: [Mention]) {
        text = words
        mentions = ComposerTokens.activeMentions(tagged, in: words)
        setCursor(text.endIndex)
    }

    private func put(_ d: MessageDraft) {
        #if os(iOS)
        puttingBack = text != d.text
        #endif
        text = d.text
        mentions = d.mentions
        attached.set(d.files, store: store)
        focus.draft.put(replyTo: d.replyTo, quotes: d.quotes)
        setCursor(text.endIndex)
    }

    private func clear() {
        text = ""
        clearSelection()
        mentions = []
        highlighted = nil
    }

    /// Keeps the field in the thread, which outlives it. While a queued
    /// message is changed, the draft is what comes back after it.
    func keepDraft() {
        thread.draft = edit?.held ?? current
        thread.queuedEdit = edit.map { ($0.item, current) }
    }

    /// Takes back what the thread kept.
    func takeDraft() {
        guard current.isEmpty, edit == nil else { return }
        if let kept = thread.queuedEdit {
            edit = QueuedEdit(item: kept.item, held: thread.draft)
            put(kept.draft)
            queueChanged()
        } else if !thread.draft.isEmpty {
            put(thread.draft)
        }
    }

    /// The chat may have been open somewhere else meanwhile: the draft that
    /// was written last is the one.
    func takeLastDraft() {
        if edit == nil, thread.draft != current { put(thread.draft) }
    }

    /// Takes a message that was not sent back into the field.
    func editUnsent(_ id: String) {
        guard let d = store.outbox.take(id) else {
            app.notice = .init(text: String(localized: "Too late to change it: it is being sent"), symbol: "paperplane.fill")
            return
        }
        // What the field held stays, below the message.
        endEdit()
        put(d.adding(current))
        focusField()
    }

    // MARK: Editing a queued message

    /// Puts a queued message in the field to change it. What the field held
    /// comes back afterwards.
    func beginEdit(_ item: Item) {
        guard case .userMessage(let d) = item.payload else { return }
        error = nil
        // First, so that the change to the text is not taken for the draft.
        edit = QueuedEdit(item: item, held: edit?.held ?? current)
        put(MessageDraft(text: item.text ?? "", mentions: d.mentions, files: d.attachments.map(DraftFile.init), replyTo: d.replyTo,
                         quotes: d.quotes.map(DraftQuote.init)))
        focusField()
    }

    /// Ends the edit, saved or not: the field gets back what it held.
    func endEdit() {
        guard let held = edit?.held else { return }
        // Files added for the change and not saved are not needed anymore.
        store.outbox.discard(attached.list)
        put(held)
        edit = nil
    }

    /// Its turn may have taken the message while it was being changed. The
    /// change stays in the field, with what the field held before below it.
    func queueChanged() {
        guard let edit, !thread.queued.contains(where: { $0.id == edit.item.id }) else { return }
        editCameTooLate(edit)
    }

    private func editCameTooLate(_ late: QueuedEdit) {
        let change = current
        edit = nil
        put(change.adding(late.held))
        // With both empty nothing in the field changes, and the thread would keep the edit.
        keepDraft()
        error = AcornError(code: "not_queued", message: String(localized: "Too late to change that message: \(bot.name) already started on it."),
                           hint: String(localized: "Your text is still here. Send it as a new message, or clear it."))
        Haptics.error()
    }

    /// Saves the change. The field keeps the text until the server took it.
    private func saveEdit() {
        guard let item = edit?.item, canSend else { return }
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
                // What was added while it was on its way is one more change to save.
                if edit?.item.id == item.id, text == d.text, attached.list.map(\.id) == d.files.map(\.id) { endEdit() }
            } catch {
                let e = AcornError.from(error)
                if e.code == "not_queued", let edit, edit.item.id == item.id { return editCameTooLate(edit) }
                // The queue may have said it already.
                if self.error == nil { self.error = e }
                Haptics.error()
            }
        }
    }

    // MARK: Keys

    /// Esc closes what is open, one thing for each press; with nothing left
    /// to close it asks for a second press and stops the bot. True when it
    /// did something.
    func escape() -> Bool {
        if dictation.isOn {
            Task { await dictation.stop(.shared) }
        } else if edit != nil {
            endEdit()
        } else if focus.find.isOpen {
            withAnimation(Motion.exit) { focus.closeFind() }
        } else if !focus.draft.quotes.isEmpty {
            withAnimation(Motion.exit) { _ = focus.draft.quotes.popLast() }
        } else if focus.draft.replyTo != nil {
            withAnimation(Motion.exit) { focus.draft.cancelReply() }
        } else if busy {
            if escapeArmed == nil { escapeArmed = Date() } else {
                escapeArmed = nil
                stop()
            }
        } else if suggestion != nil {
            suggested.dismiss()
        } else {
            return false
        }
        return true
    }

    #if os(macOS)
    /// Return, Tab, the arrows and Escape work the menu while it is open.
    /// Otherwise: ↩ sends, ⇧↩ and ⌥↩ make a new line (⌥↩ does the other
    /// main action while the bot works), ⌘↩ sends too. With "⌘Return sends"
    /// ↩ makes a new line and ⌥⌘↩ does the other main action. ↑ in an empty field
    /// changes the last queued message or brings back the last one sent.
    /// True when the key was handled here; the text view does the rest.
    func handleKey(_ key: ComposerKey) -> Bool {
        if let menu {
            switch key.name {
            case .up, .down:
                guard key.plain, !menu.rows.isEmpty else { break }
                let i = menu.rows.firstIndex { $0.id == chosen(in: menu)?.id } ?? 0
                let next = min(max(i + (key.name == .down ? 1 : -1), 0), menu.rows.count - 1)
                highlighted = menu.rows[next].id
                return true
            case .escape:
                dismissed = dismissKey(menu.trigger)
                return true
            case .tab, .return:
                guard !key.shift, !key.option, !key.control else { break }
                if let row = chosen(in: menu) {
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
            if text.isEmpty, attached.isEmpty, edit == nil, kind.isChat, let last = thread.queued.last {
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
            if around.sendKey == .commandReturn && !key.command { return false }
            if key.shift || key.control { return false }
            if key.option {
                // While the bot works ⌥↩ does the other main action; else a new line.
                guard busy, edit == nil, let alternate else { return false }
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
        guard edit == nil, attached.isEmpty else { return false }
        let shown = recall.flatMap { $0.text == text ? $0.index : nil }
        guard text.isEmpty || shown != nil else { return false }
        let history = sentMessages
        if older {
            guard editor.cursorOnFirstLine() else { return false }
            let i = (shown ?? history.count) - 1
            guard history.indices.contains(i) else { return !text.isEmpty }
            show(history[i], index: i)
        } else {
            guard let shown, editor.cursorOnLastLine() else { return false }
            if history.indices.contains(shown + 1) { show(history[shown + 1], index: shown + 1) } else { clear() }
        }
        return true
    }

    private func show(_ message: String, index: Int) {
        recall = (index, message)
        text = message
        setCursor(text.endIndex)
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

    /// Takes a picture of a window or a part of the screen into the draft.
    func capture(_ kind: ScreenGrab.Kind) {
        guard ScreenGrab.isAllowed else {
            panel = .screenAccess(kind)
            return
        }
        attempt { [self] in
            guard let data = try await ScreenGrab.take(kind) else { return }
            attached.add(name: ScreenGrab.name(), mime: "image/png", data: data, store: store)
            NSApp.activate()
            focusField()
        }
    }

    /// Starts Acorn again for a new permission, with the draft kept.
    func reopenApp() {
        endEdit()
        thread.draft = current
        store.saveDrafts()
        // macOS does not quit an app with an open sheet, and the button is in one.
        panel = nil
        attempt {
            for _ in 0..<30 where AppRestart.isBlocked { try await Task.sleep(for: .milliseconds(100)) }
            try AppRestart.now()
        }
    }
    #endif
}
