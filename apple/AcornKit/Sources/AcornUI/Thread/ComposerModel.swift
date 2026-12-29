import SwiftUI

enum ComposerPanel: Identifiable {
    case routine(String)
    case files
    case help
    case markup(DraftFile)
    #if os(macOS)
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

@MainActor
@Observable
final class ComposerModel {
    struct Surroundings: Equatable {
        var bot: Bot
        var kind: ThreadKind
        var hasVoiceMode: Bool
        var busyEnter: BusyDelivery
        var sendKey: SendKey
        var suggests: Bool
    }

    struct QueuedEdit {
        var item: Item
        var held: MessageDraft
    }

    enum MainAction { case send, stop, call }

    struct Menu {
        var trigger: ComposerTrigger
        var groups: [SuggestionGroup]
        var rows: [Suggestion]
    }

    var around: Surroundings
    @ObservationIgnored let store: AcornStore
    @ObservationIgnored let app: AppModel
    @ObservationIgnored let focus: ThreadFocus

    var text = ""
    private(set) var mentions: [Mention] = []
    let attached = DraftFiles()
    var error: AcornError?
    private(set) var edit: QueuedEdit?
    var escapeArmed: Date?
    let dictation = ComposerDictation()
    let suggested = SuggestedMessage()

    var panel: ComposerPanel?
    var showsPicker = false
    var proposedBrain: Brain?
    var showsFileImporter = false
    var showsVoice = false
    var preparesCall = false
    var asksToSwitchCall = false

    var highlighted: String?
    private var dismissed: String?
    private var files: [IndexedFile] = []
    private var filesLoading = false

    #if os(macOS)
    @ObservationIgnored let editor = ComposerEditor()
    var selection = NSRange(location: 0, length: 0)
    private var recall: (index: Int, text: String)?
    #else
    var selection: TextSelection?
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
    var thread: ThreadStore { store.thread(for: bot) }

    var current: MessageDraft {
        MessageDraft(text: text, mentions: mentions, files: attached.list, replyTo: focus.draft.replyTo, quotes: focus.draft.quotes)
    }

    var busy: Bool { bot.status.state.isBusy }
    var canSend: Bool { current.canSend && attached.reading == 0 }
    var hasDraft: Bool { !current.isEmpty || attached.reading > 0 }

    var holdsTheFieldOpen: Bool {
        !text.isEmpty || !attached.isEmpty || attached.reading > 0 || dictation.showsBar || suggestion != nil
    }

    var primary: BusyDelivery {
        switch kind {
        case .chat: around.busyEnter.effective(canSteer: bot.status.canSteer)
        case .task: bot.status.canSteer ? .steer : .now
        case .group, .side: .queue
        }
    }
    var alternate: BusyDelivery? { kind.isChat ? primary.alternate(canSteer: bot.status.canSteer) : nil }

    private var canCall: Bool { around.hasVoiceMode && kind.isChat && store.has(.voice) }
    var mainAction: MainAction {
        if canSend { return .send }
        if busy { return .stop }
        if answerIsStarting { return .send }
        return canCall && edit == nil && attached.reading == 0 ? .call : .send
    }

    private var answerIsStarting: Bool { bot.status.queueLength > 0 || thread.items.last?.localSend?.stage == .sending }

    var answer: Item? {
        guard around.suggests, !busy, kind.isChat, edit == nil else { return nil }
        return SuggestedMessage.answer(in: thread)
    }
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

    func focusField() {
        #if os(macOS)
        editor.focus()
        #else
        focus.draft.takeKeyboard()
        #endif
    }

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

    func textChanged(from old: String, to new: String) {
        #if os(iOS)
        if let paste = LongPaste.inserted(old, new), !puttingBack {
            text = ComposerEdit(range: NSRange(location: paste.range.location, length: (paste.text as NSString).length), text: "", selection: NSRange())
                .applied(to: new)
            addPaste(paste.text)
            return
        }
        puttingBack = false
        if let edit = Self.listContinuation(old, new) {
            text = edit.applied(to: old)
            if let i = index(utf16: edit.selection.location) { setCursor(i) }
            return
        }
        #endif
        dictation.textChanged(to: new, center: .shared)
        if new.count == old.count + 1, let cursor, let done = ComposerTokens.finishedEmoji(in: new, cursor: cursor) {
            replace(done.range, with: done.emoji)
            return
        }
        let kept = ComposerTokens.activeMentions(mentions, in: new)
        if kept.count != mentions.count { mentions = kept }
    }

    #if os(iOS)
    private static func listContinuation(_ old: String, _ new: String) -> ComposerEdit? {
        guard new.utf16.count == old.utf16.count + 1 else { return nil }
        let diff = ComposerEdit.between(old, new, selection: NSRange())
        guard diff.range.length == 0, diff.text == "\n" else { return nil }
        return ComposerEditing.newLine(in: old, selection: NSRange(location: diff.range.location, length: 0))
    }
    #endif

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

    private func replace(_ range: Range<String.Index>, with insert: String) {
        var piece = insert
        if piece.hasSuffix(" "), range.upperBound < text.endIndex, text[range.upperBound] == " " { piece.removeLast() }
        let offset = text.distance(from: text.startIndex, to: range.lowerBound) + piece.count + (piece == insert ? 0 : 1)
        var t = text
        t.replaceSubrange(range, with: piece)
        text = t
        setCursor(t.index(t.startIndex, offsetBy: min(offset, t.count)))
        highlighted = nil
        focusField()
    }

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
        focusField()
        #endif
    }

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

    func chosen(in menu: Menu) -> Suggestion? {
        menu.rows.first { $0.id == highlighted }
            ?? (menu.trigger.query.isEmpty ? menu.rows.first(where: \.isCurrent) : nil)
            ?? menu.rows.first
    }

    func triggerChanged() {
        guard let trigger else { dismissed = nil; return }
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

    func prepare() async {
        if kind.isChat { await store.loadCommands(botId: bot.id) }
        guard (try? await Task.sleep(for: .seconds(1))) != nil else { return }
        loadFiles()
    }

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

    private func runTyped(_ command: AcornCommand, args: String) {
        guard kind.isChat || command == .stop || builder.isAvailable(command) else {
            fail(String(localized: "/\(command.rawValue) works in a bot's own chat, not \(kind.place)."))
            return
        }
        let typed = text, tagged = mentions
        clear()
        if command.argumentHint == nil, !args.isEmpty { fill(args, tagged) }
        if !run(command, args: args) { fill(typed, tagged) }
    }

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

    func propose(_ brain: Brain) {
        guard !brain.sameSource(as: bot.brain) else { return switchBrain(brain) }
        attempt { [self] in
            if try await store.previewIfContextIsLost(botId: bot.id, to: brain) != nil {
                proposedBrain = brain
                showsPicker = true
            } else { switchBrain(brain) }
        }
    }

    func switchBrain(_ brain: Brain) {
        guard brain != bot.brain else { return }
        attempt { [self] in _ = try await store.switchBrain(botId: bot.id, to: brain) }
    }

    private func call() {
        switch app.botOnCall?.id {
        case nil: startCall()
        case bot.id: app.showCall()
        case _ where app.hasLiveCall: asksToSwitchCall = true
        default: endOtherCallAndStart()
        }
    }

    func endOtherCallAndStart() {
        app.root.endCall()
        startCall()
    }

    private func startCall() {
        let center = SpeechCenter.shared
        Task {
            let known = center.status(store)
            let state = known == .ready ? known : await center.loadInfo(store)?.status.state
            if state == nil || state == .ready { showsVoice = true } else { preparesCall = true }
            if known == .ready { await center.loadInfo(store) }
        }
    }

    func callIfPossible() { if canCall { call() } }

    private func stop() {
        Haptics.soft()
        attempt { [self] in try await thread.cancelTurn() }
    }

    private func attempt(_ work: @escaping () async throws -> Void) {
        Task { do { try await work() } catch { self.error = AcornError.from(error) } }
    }

    func perform(_ action: MainAction) {
        switch action {
        case .send: send()
        case .stop: stop()
        case .call: call()
        }
    }

    func send(_ how: BusyDelivery? = nil) {
        if dictation.isOn {
            Task {
                await dictation.stop(.shared)
                send(how)
            }
            return
        }
        if edit != nil { return saveEdit() }
        if let (name, args) = ComposerTokens.slashCommand(in: text), let command = AcornCommand.named(name) {
            return runTyped(command, args: args)
        }
        guard canSend else { return }
        var message = current
        message.mentions = ComposerTokens.activeMentions(mentions, in: text)
        let deliver = busy ? (how ?? primary).effective(canSteer: bot.status.canSteer) : .queue
        do {
            try thread.post(message, deliver: deliver)
        } catch {
            self.error = AcornError.from(error)
            Haptics.error()
            return
        }
        clear()
        attached.releaseWithoutDeleting()
        focus.draft.clear()
        error = nil
        Haptics.tap()
    }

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

    func keepDraft() {
        thread.draft = edit?.held ?? current
        thread.queuedEdit = edit.map { ($0.item, current) }
    }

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

    func takeLastDraft() {
        if edit == nil, thread.draft != current { put(thread.draft) }
    }

    func editUnsent(_ id: String) {
        guard let d = store.outbox.take(id) else {
            app.notice = .init(text: String(localized: "Too late to change it: it is being sent"), symbol: "paperplane.fill")
            return
        }
        endEdit()
        put(d.adding(current))
        focusField()
    }

    func beginEdit(_ item: Item) {
        guard case .userMessage(let d) = item.payload else { return }
        error = nil
        edit = QueuedEdit(item: item, held: edit?.held ?? current)
        put(MessageDraft(text: item.text ?? "", mentions: d.mentions, files: d.attachments.map(DraftFile.init), replyTo: d.replyTo,
                         quotes: d.quotes.map(DraftQuote.init)))
        focusField()
    }

    func endEdit() {
        guard let held = edit?.held else { return }
        store.outbox.discard(attached.list)
        put(held)
        edit = nil
    }

    func queueChanged() {
        guard let edit, !thread.queued.contains(where: { $0.id == edit.item.id }) else { return }
        editCameTooLate(edit)
    }

    private func editCameTooLate(_ late: QueuedEdit) {
        let change = current
        edit = nil
        put(change.adding(late.held))
        keepDraft()
        error = AcornError(code: "not_queued", message: String(localized: "Too late to change that message: \(bot.name) already started on it."),
                           hint: String(localized: "Your text is still here. Send it as a new message, or clear it."))
        Haptics.error()
    }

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
                if edit?.item.id == item.id, text == d.text, attached.list.map(\.id) == d.files.map(\.id) { endEdit() }
            } catch {
                let e = AcornError.from(error)
                if e.code == "not_queued", let edit, edit.item.id == item.id { return editCameTooLate(edit) }
                if self.error == nil { self.error = e }
                Haptics.error()
            }
        }
    }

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
                guard busy, edit == nil, let alternate else { return false }
                send(alternate)
                return true
            }
            send()
            return true
        }
    }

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

    func reopenApp() {
        endEdit()
        thread.draft = current
        store.saveDrafts()
        panel = nil
        attempt {
            for _ in 0..<30 where AppRestart.isBlocked { try await Task.sleep(for: .milliseconds(100)) }
            try AppRestart.now()
        }
    }
    #endif
}
