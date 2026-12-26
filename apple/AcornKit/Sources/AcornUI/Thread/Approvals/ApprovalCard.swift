import SwiftUI

/// A request that waits for the user: a permission, a question from
/// `ask_user`, or a secret a bot needs. Used in the thread, in the Inbox and
/// in the menu bar.
///
/// One sentence says what the bot wants, its own words say why, and only
/// what matters for a yes or no follows. The rest is one click away.
public struct ApprovalCard: View {
    public var request: ApprovalRequest
    public var compactWhenDone: Bool
    public var showsBot: Bool
    /// Inside a stack: no box and no headline, the row above has both.
    var embedded = false
    var onDecided: () -> Void = {}

    #if os(iOS)
    private static let noteButton: CGFloat = 40
    #else
    private static let noteButton: CGFloat = 26
    #endif

    enum Panel { case none, always, deny }

    @Environment(AcornStore.self) private var store
    @Environment(\.dynamicTypeSize) private var typeSize
    @Environment(\.approvalKeys) private var keys
    @State private var panel = Panel.none
    @State private var busy = false
    @State private var error: AcornError?
    @State private var note = ""
    @State private var email: EmailEdit?
    @State private var showsInput = false
    @State private var decidedLocally: ApprovalState?
    @FocusState private var noteFocused: Bool

    public init(request: ApprovalRequest, compactWhenDone: Bool = false, showsBot: Bool = false) {
        self.request = request
        self.compactWhenDone = compactWhenDone
        self.showsBot = showsBot
    }

    init(embedded request: ApprovalRequest, onDecided: @escaping () -> Void) {
        self.init(request: request)
        embedded = true
        self.onDecided = onDecided
    }

    /// The live state (the inbox list drops decided requests).
    private var displayed: ApprovalRequest {
        var req = store.approvals.first { $0.id == request.id } ?? request
        if let s = decidedLocally, req.state == .pending { req.state = s }
        return req
    }

    public var body: some View {
        let req = displayed
        if compactWhenDone {
            // The card turns into one line as soon as the store sends the answer
            // (`AcornStore.decide`). The stack makes that one change to animate.
            ZStack(alignment: .topLeading) { card(req) }
                .animation(Motion.standard, value: req.state)
        } else {
            card(req)
        }
    }

    @ViewBuilder private func card(_ req: ApprovalRequest) -> some View {
        if req.isBlockedByCheck {
            BlockedApprovalCard(request: req, bot: botName(req))
        } else if req.state != .pending && compactWhenDone {
            ResolvedApprovalRow(request: req)
        } else if embedded {
            content(req)
        } else {
            VStack(alignment: .leading, spacing: 10) {
                headline(req)
                content(req)
            }
            .padding(12)
            .acornSurface(stroke: tint(req).opacity(0.45), lineWidth: 1.2)
            .accessibilityElement(children: .contain)
            .accessibilityLabel("Request from \(botName(req))")
        }
    }

    private func botName(_ req: ApprovalRequest) -> String { store.bot(req.botId)?.name ?? String(localized: "A bot") }

    private func tint(_ req: ApprovalRequest) -> Color {
        req.isQuestion ? AcornColor.sky : req.isSecretRequest ? AcornColor.plum : AcornColor.amber
    }

    /// Not while a rule is chosen: "Allow and Remember" sends the mail as the bot wrote it.
    static func canEditEmail(_ req: ApprovalRequest, busy: Bool, panel: Panel) -> Bool {
        req.state == .pending && !busy && panel != .always
    }

    // MARK: What it says

    private func headline(_ req: ApprovalRequest) -> some View {
        HStack(alignment: .top, spacing: 10) {
            if showsBot, let bot = store.bot(req.botId) {
                BlobView(avatar: bot.avatar, animated: false).frame(width: 30, height: 30)
            } else {
                SymbolTile(req.isQuestion ? "questionmark.bubble.fill" : req.isSecretRequest ? "key.fill" : "hand.raised.fill", tint: tint(req))
            }
            VStack(alignment: .leading, spacing: 3) {
                ApprovalSentence(request: req, bot: botName(req))
                ApprovalReason(request: req)
            }
            .frame(maxWidth: .infinity, minHeight: 28, alignment: .leading)
        }
    }

    @ViewBuilder private func content(_ req: ApprovalRequest) -> some View {
        VStack(alignment: .leading, spacing: 10) {
            if req.isPermission {
                ApprovalWarnings(request: req)
                if let mail = req.editableEmail {
                    ApprovalEmailView(original: mail, from: req.emailFrom, replyTo: req.emailReplyTo, files: req.emailFiles,
                                      edited: $email, canEdit: Self.canEditEmail(req, busy: busy, panel: panel))
                        .onChange(of: email) { keys.reading.wrappedValue = request.id }
                } else if !req.changes.isEmpty {
                    ApprovalChangesView(changes: req.changes)
                } else if req.kind == .apple || req.kind == .mail {
                    AppleRequestPreview(request: req)
                } else if let preview = req.extraPreview {
                    ApprovalPreviewBlock(request: req, preview: preview)
                }
            }
            if req.state == .pending { ApprovalReviewNote(request: req).transition(.reveal) }
            if let error { ErrorMessageView(error) }
            if req.state == .pending {
                Group {
                    if !store.mayAnswer(req) {
                        LimitedLine(LimitedDevice.why(req))
                    } else if req.isQuestion {
                        QuestionForm(request: req, busy: busy) { body in send(req, body) }
                    } else if req.isSecretRequest {
                        SecretRequestForm(request: req, bot: botName(req), busy: busy,
                                          save: { value, all in saveSecret(req, value, all) }, dismiss: { send(req, .init(.deny)) })
                    } else {
                        permissionActions(req)
                    }
                }
                .disabled(busy)
                footer(req)
            } else {
                Text(ApprovalWords.state(req)).font(.acornCaption.weight(.medium)).foregroundStyle(AcornColor.inkSecondary)
            }
            if showsInput, let input = req.input, !input.isNull {
                CodeBlockView(code: input.prettyJSON, language: "json", label: ApprovalWords.toolName(req), maxHeight: 260)
                    .transition(.reveal)
            }
        }
    }

    /// Why Acorn asks, the raw input, and how long the card stays.
    private func footer(_ req: ApprovalRequest) -> some View {
        FlowLayout(spacing: 10) {
            ApprovalExpiryLabel(request: req)
            ApprovalBecauseLink(request: req)
            if req.isPermission, let input = req.input, !input.isNull {
                Button(showsInput ? "Hide input" : "Show input") { Motion.toggle(opening: !showsInput) { showsInput.toggle() } }
                    .buttonStyle(.plain)
                    .foregroundStyle(AcornColor.inkSecondary)
                    .help("What the tool gets, as it is")
                    .accessibilityHint("Shows what the tool gets, as it is")
            }
        }
        .font(.acornMicro)
        .foregroundStyle(AcornColor.inkTertiary)
    }

    // MARK: Yes and no

    @ViewBuilder private func permissionActions(_ req: ApprovalRequest) -> some View {
        switch panel {
        case .none:
            ViewThatFits(in: .horizontal) {
                HStack(spacing: 8) { buttons(req); Spacer(minLength: 0) }
                HStack(spacing: 4) { buttons(req); Spacer(minLength: 0) }
                // Small phones and large text: yes on one line, no below it.
                FlowLayout(spacing: 8) { buttons(req) }
            }
            if email == nil, store.maySetUp { RuleSuggestionLine(request: req) { open(.always) } }
        case .always:
            AlwaysAllowPanel(request: req, bot: botName(req), shortcut: keys.shortcut(.allowAlways, for: req.id),
                             confirm: { scope in
                                 var body = ApprovalDecisionRequest(.allowAlways)
                                 body.scope = scope
                                 send(req, body)
                             }, back: { close() })
                .transition(.reveal)
        case .deny:
            denyPanel(req).transition(.reveal)
        }
    }

    @ViewBuilder private func buttons(_ req: ApprovalRequest) -> some View {
        let changed = email != nil
        Button {
            var body = ApprovalDecisionRequest(.allowOnce)
            body.email = email
            send(req, body)
        } label: {
            HStack(spacing: 5) {
                if busy { ProgressView().controlSize(.mini) }
                Text(changed ? String(localized: "Allow With Your Changes") : req.kind == .apple && req.sendsText ? String(localized: "Send") : req.site.map { String(localized: "Allow \($0)") } ?? String(localized: "Allow Once"))
                    .lineLimit(typeSize.isAccessibilitySize ? 3 : 1).truncationMode(.middle)
            }
        }
        .buttonStyle(.acornPrimary(small: true))
        .keyboardShortcut(keys.shortcut(.approve, for: req.id))
        .help(keys.hint(req.site == nil ? String(localized: "Allow once") : String(localized: "Adds it to the websites of this bot"), .approve, for: req.id))
        // The changed mail is for this one time: a rule is about the
        // recipients the bot asked for.
        if !req.ruleChoices.isEmpty && !changed && store.maySetUp {
            Button("Always Allow…") { open(.always) }
                .buttonStyle(.acornSecondary(small: true))
                .keyboardShortcut(keys.shortcut(.allowAlways, for: req.id))
                .help(keys.hint(String(localized: "Choose what this bot may do without asking"), .allowAlways, for: req.id))
        }
        HStack(spacing: 4) {
            Button("Deny") { send(req, .init(.deny)) }
                .buttonStyle(.acornSecondary(small: true, tint: AcornColor.rust))
                .keyboardShortcut(keys.shortcut(.deny, for: req.id))
                .help(keys.hint(String(localized: "Deny"), .deny, for: req.id))
            Button { open(.deny) } label: { Image(systemName: "text.bubble") }
                .buttonStyle(.acornIcon(size: Self.noteButton))
                .keyboardShortcut(keys.shortcut(.denyWithNote, for: req.id))
                .help(keys.hint(String(localized: "Deny and say why"), .denyWithNote, for: req.id))
                .accessibilityLabel("Deny and say why")
        }
    }

    private func denyPanel(_ req: ApprovalRequest) -> some View {
        VStack(alignment: .leading, spacing: 8) {
            ApprovalField(String(localized: "Why not, or what to do instead"), text: $note, lines: 1...5)
                .focused($noteFocused)
                .onSubmit { deny(req) }
                .onAppear { noteFocused = true }
            HStack(spacing: 8) {
                Button("Deny") { deny(req) }
                    .buttonStyle(.acornPrimary(small: true, danger: true))
                Button("Back") { close() }.buttonStyle(.acornSecondary(small: true)).keyboardShortcut(.cancelAction)
                Text("\(botName(req)) reads this and goes on.").font(.acornCaption).foregroundStyle(AcornColor.inkTertiary)
            }
        }
    }

    private func deny(_ req: ApprovalRequest) {
        let text = note.trimmingCharacters(in: .whitespacesAndNewlines)
        send(req, .init(.deny, answer: text.isEmpty ? nil : text))
    }

    private func open(_ p: Panel) {
        keys.reading.wrappedValue = request.id
        Motion.toggle(opening: true) { panel = p }
    }
    private func close() { Motion.toggle(opening: false) { panel = .none } }

    // MARK: Sending

    private func send(_ req: ApprovalRequest, _ body: ApprovalDecisionRequest) {
        run(body.decision == ApprovalDecision.deny.rawValue ? .denied : .allowed) { try await store.decide(req, with: body) }
    }

    private func saveSecret(_ req: ApprovalRequest, _ value: String, _ allBots: Bool) {
        run(.allowed) { try await store.saveSecret(for: req, value: value, allBots: allBots) }
    }

    private func run(_ state: ApprovalState, _ work: @escaping () async throws -> Void) {
        guard !busy else { return }
        busy = true
        error = nil
        Task {
            do {
                try await work()
                withAnimation(Motion.standard) { decidedLocally = state }
                onDecided()
                if state == .denied { Haptics.warning() } else { Haptics.success() }
            } catch {
                let e = AcornError.from(error)
                // The user closed the question of Face ID: the card is as it was.
                if e.code != "cancelled" {
                    self.error = e
                    Haptics.error()
                }
            }
            busy = false
        }
    }
}

/// What is left of a card in the thread: one line. An ended card can be
/// given back to the bot from here.
struct ResolvedApprovalRow: View {
    var request: ApprovalRequest
    @Environment(AcornStore.self) private var store
    /// The server does not have the answer yet, and that takes long.
    private var isOnItsWay: Bool { store.unconfirmedAnswers.contains(request.id) }
    @State private var asking = false
    @State private var asked = false
    @State private var error: AcornError?

    var body: some View {
        let req = request
        let ok = req.state == .allowed
        let title = ToolTitle.approvalTitle(req.title, server: req.server, tool: req.tool)
        VStack(alignment: .leading, spacing: 6) {
            HStack(spacing: 6) {
                // Done and allowed: a quiet line in the bot's turn, like
                // "Thought for 6s". Denied, expired, cancelled: kept visible.
                HStack(spacing: 6) {
                    if ok {
                        Image(systemName: "checkmark").font(.system(size: 9, weight: .bold)).foregroundStyle(AcornColor.moss)
                    } else {
                        Image(systemName: req.state == .denied ? "xmark.shield.fill" : "clock.badge.xmark").foregroundStyle(req.state == .denied ? AcornColor.rust : AcornColor.inkTertiary)
                    }
                    Text(title).font(.acornCaption.weight(.medium)).foregroundStyle(AcornColor.ink).lineLimit(1).truncationMode(.middle)
                    Text((ok ? ApprovalWords.state(req).afterOtherWords : "· " + ApprovalWords.state(req)) + (isOnItsWay ? " · " + String(localized: "sending…") : ""))
                        .font(.acornCaption).foregroundStyle(AcornColor.inkSecondary).lineLimit(1)
                }
                .padding(.horizontal, ok ? 0 : 10).padding(.vertical, ok ? 0 : 6)
                .background((ok ? .clear : req.state == .denied ? AcornColor.rust : AcornColor.inkTertiary).opacity(0.09), in: Capsule())
                .accessibilityElement(children: .combine)
                .help(req.answer.map { String(localized: "“\($0)”") } ?? title)
                if req.canAskAgain && !asked && store.mayApprove {
                    Button { ask() } label: {
                        HStack(spacing: 5) {
                            if asking { ProgressView().controlSize(.mini) }
                            Text("Ask Again")
                        }
                    }
                    .buttonStyle(.acornSecondary(small: true))
                    .disabled(asking)
                    .help("Gives the request back to the bot, which asks you again if it still needs it")
                    .layoutPriority(1)
                }
            }
            if let error { ErrorMessageView(error) }
        }
    }

    private func ask() {
        asking = true
        error = nil
        Task {
            do { try await store.api.askAgain(approval: request.id); asked = true } catch { self.error = AcornError.from(error) }
            asking = false
        }
    }
}
