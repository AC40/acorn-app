import AcornBlob
import AcornKit
import SwiftUI

/// The share sheet: what is shared, a note, and the bot it goes to.
@MainActor
@Observable
public final class ShareSheetModel {
    public enum Phase: Hashable {
        case loading
        /// No server is paired.
        case signedOut
        /// The app lock is on.
        case locked
        case ready
        case sending(Double)
        case sent
        /// Kept: the app sends it later.
        case kept(String)
        /// The server said no.
        case refused(String, hint: String?)

        /// The same during the whole upload: only another page is animated.
        var page: Phase { if case .sending = self { .sending(0) } else { self } }
    }

    public private(set) var phase = Phase.loading
    public private(set) var content = ShareContent()
    public private(set) var chats: [GlanceChat] = []
    public private(set) var recents = ShareRecents()
    /// The list is from the last time: the server does not answer.
    public private(set) var isOffline = false
    /// Why there is no list.
    public private(set) var listProblem: String?
    public var note = ""
    public var query = ""
    public var chosen: String?
    public let lock: AppLock

    let space: SharedSpace
    let credentials: (any CredentialStore)?
    let transport: any HTTPTransport
    let sender: ShareSender
    private var stage: ShareOutbox.Stage?
    private var account: ServerAccount?
    private var itemId: String?
    private var work: Task<Void, Never>?
    /// Closes the sheet.
    public var close: () -> Void = {}

    public init(space: SharedSpace = .current, credentials: (any CredentialStore)? = SharedCredentialStore.current, authenticator: any Authenticator = DeviceAuthenticator(),
                transport: any HTTPTransport = URLSessionTransport.brief, files: any FileTransport = URLSessionFileTransport()) {
        self.space = space
        self.credentials = credentials
        self.transport = transport
        sender = ShareSender(space: space, credentials: credentials, transport: transport, files: files)
        lock = AppLock(space: space, authenticator: authenticator)
    }

    private var outbox: ShareOutbox { ShareOutbox(space: space) }

    // MARK: Start

    /// - extract: reads the shared things into the stage.
    public func start(_ extract: @escaping (ShareOutbox.Stage) async -> ShareContent) async {
        guard let account = try? SharedAccount.active(in: space, credentials: credentials) else {
            phase = .signedOut
            return
        }
        self.account = account
        // Read at once: the other app may close before the user unlocks.
        do {
            let s = try outbox.stage()
            stage = s
            content = await extract(s)
        } catch { content.problems.append(AcornError.from(error).message) }
        // The app itself may be open and unlocked right now.
        guard !space.isLocked else {
            phase = .locked
            await unlock()
            return
        }
        await opened()
    }

    public func unlock() async {
        lock.followSharedLock()
        await lock.unlock()
        if !lock.isLocked { await opened() }
    }

    private func opened() async {
        guard let account else { return }
        recents = outbox.recents
        if let saved: ShareChats = space.read(.chats), saved.accountId == account.id { show(saved.chats) }
        phase = .ready
        let api = APIClient(account: account, transport: transport)
        do {
            async let groups = try? api.groups()
            async let list = try? api.chatList()
            let bots = try await api.bots()
            let g = Glance(accountId: account.id, bots: bots, groups: await groups ?? [], chatList: await list ?? ChatList())
            show(g.chats.map(\.forPicker))
            space.write(ShareChats(accountId: account.id, chats: chats), to: .chats)
        } catch {
            let e = AcornError.from(error)
            isOffline = !chats.isEmpty
            if chats.isEmpty || e.isUnauthorized { listProblem = [e.message, e.hint].compactMap { $0 }.joined(separator: " ") }
        }
    }

    private func show(_ list: [GlanceChat]) {
        // Hidden ones come last, but they are there.
        chats = list.filter { !$0.away } + list.filter(\.away)
        if chosen == nil || !chats.contains(where: { $0.id == chosen }) {
            // One tap for the usual case: the bot of the last time.
            chosen = recents.split(chats).recent.first?.id ?? (chats.count == 1 ? chats[0].id : nil)
        }
    }

    // MARK: The list

    public var sections: (recent: [GlanceChat], others: [GlanceChat]) {
        let q = query.trimmingCharacters(in: .whitespaces)
        guard q.isEmpty else {
            return ([], chats.filter { $0.name.localizedStandardContains(q) || $0.handle.localizedStandardContains(q) || $0.role.localizedStandardContains(q) })
        }
        return recents.split(chats)
    }

    public var canSend: Bool {
        guard phase == .ready, chosen != nil else { return false }
        return !content.isEmpty || !note.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
    }

    public func remove(_ file: ShareFile) {
        stage?.remove(file)
        content.files.removeAll { $0.id == file.id }
    }

    public func url(of file: ShareFile) -> URL? { itemId.map { outbox.url(of: file, in: $0) } ?? stage?.url(of: file) }

    // MARK: Send

    public func send() {
        guard canSend, let account, let chat = chats.first(where: { $0.id == chosen }) else { return }
        do {
            // None yet when there was no room on the disk as the sheet opened.
            let stage = try stage ?? outbox.stage()
            self.stage = stage // the next try and Cancel need it when saving fails
            let item = ShareItem(id: stage.id, accountId: account.id, chat: chat, text: content.message(note: note), files: content.files)
            // On disk first: from here nothing can lose it.
            try outbox.save(item, from: stage)
            itemId = item.id
        } catch {
            content.problems = [AcornError.from(error).message]
            return
        }
        stage = nil
        outbox.noteUse(of: chat.id)
        attempt()
    }

    public func attempt() {
        guard let itemId else { return }
        phase = .sending(0)
        work = Task {
            let outcome = await sender.send(itemId) { p in Task { @MainActor [weak self] in if case .sending = self?.phase { self?.phase = .sending(p) } } }
            switch outcome {
            case .sent:
                phase = .sent
                try? await Task.sleep(for: .milliseconds(700))
                close()
            case .waiting(let e): phase = .kept(e.code == "cancelled" ? "" : e.message)
            case .refused(let e): phase = .refused(e.message, hint: e.hint)
            case .busy: phase = .sent; close()
            }
        }
    }

    /// Closes. Something that is on its way stays: the app sends it.
    public func dismiss() {
        work?.cancel()
        stage?.discard()
        close()
    }

    /// The user does not want to send it any more.
    public func delete() {
        work?.cancel()
        if let itemId { outbox.remove(itemId) }
        close()
    }

    public var chosenName: String { chats.first { $0.id == chosen }?.name ?? String(localized: "the bot") }

    #if DEBUG
    /// For pictures.
    func show(_ phase: Phase, content: ShareContent, chats: [GlanceChat], recents: ShareRecents = ShareRecents(), offline: Bool = false) {
        self.content = content
        self.recents = recents
        self.chats = []
        show(chats)
        isOffline = offline
        self.phase = phase
        if phase == .locked { lock.show(locked: true) }
    }
    #endif
}

public struct ShareSheetView: View {
    @Bindable var model: ShareSheetModel
    @FocusState private var noteFocused: Bool

    public init(model: ShareSheetModel) { self.model = model }

    public var body: some View {
        VStack(spacing: 0) {
            bar
            Rectangle().fill(AcornColor.hairline).frame(height: 1)
            page.frame(maxWidth: .infinity, maxHeight: .infinity)
        }
        // It stands alone: a see-through page would show the other app.
        .background(SolidPage().ignoresSafeArea())
        .tint(AcornColor.accent)
        .animation(Motion.quick, value: model.phase.page)
    }

    private var bar: some View {
        ZStack {
            Text("Send to a Bot").font(.acornHeadline).foregroundStyle(AcornColor.ink).accessibilityAddTraits(.isHeader)
            HStack {
                Button(isOver ? "Close" : "Cancel") { model.dismiss() }.buttonStyle(.acornSecondary(small: true)).keyboardShortcut(.cancelAction)
                    .accessibilityIdentifier("share.cancel")
                Spacer()
                if model.phase == .ready {
                    Button("Send") { model.send() }.buttonStyle(.acornPrimary(small: true)).keyboardShortcut(.return, modifiers: .command)
                        .disabled(!model.canSend).accessibilityIdentifier("share.send")
                }
            }
        }
        .padding(.horizontal, Space.l).padding(.vertical, Space.m)
    }

    private var isOver: Bool {
        switch model.phase {
        case .sent, .kept, .refused, .signedOut: true
        default: false
        }
    }

    @ViewBuilder private var page: some View {
        switch model.phase {
        case .loading: ProgressView().controlSize(.regular).accessibilityLabel("Loading")
        case .signedOut: EmptyStateView(symbol: "server.rack", title: String(localized: "Not connected"), message: String(localized: "Open Acorn and connect it to your server. Then you can share to your bots."))
        case .locked: AppLockScreen(lock: model.lock) { await model.unlock() }
        case .ready: form
        case .sending(let p): sending(p)
        case .sent: EmptyStateView(symbol: "checkmark", title: String(localized: "Sent"), message: String(localized: "\(model.chosenName) has it."))
        case .kept(let why):
            EmptyStateView(symbol: "tray.and.arrow.up", title: String(localized: "Kept for later"), message: (why.isEmpty ? "" : why + " ") + String(localized: "Acorn sends it to \(model.chosenName) when it can reach the server.")) {
                HStack(spacing: Space.s) {
                    Button("Delete") { model.delete() }.buttonStyle(.acornSecondary(small: true, tint: AcornColor.rust))
                    Button("Try Again") { model.attempt() }.buttonStyle(.acornPrimary(small: true))
                }
            }
        case .refused(let why, let hint):
            EmptyStateView(symbol: "exclamationmark.circle", title: String(localized: "Not sent"), message: [why, hint].compactMap { $0 }.joined(separator: " ")) {
                HStack(spacing: Space.s) {
                    Button("Delete") { model.delete() }.buttonStyle(.acornSecondary(small: true, tint: AcornColor.rust))
                    Button("Try Again") { model.attempt() }.buttonStyle(.acornPrimary(small: true))
                }
            }
        }
    }

    private func sending(_ p: Double) -> some View {
        VStack(spacing: Space.l) {
            if let c = model.chats.first(where: { $0.id == model.chosen }) { ShareFace(chat: c, size: 64) }
            Text("Sending to \(model.chosenName)…").font(.acornHeadline).foregroundStyle(AcornColor.ink)
            if !model.content.files.isEmpty {
                ProgressView(value: p).tint(AcornColor.accent).frame(maxWidth: 240)
                    .accessibilityLabel("Uploading").accessibilityValue(Text(p, format: .percent.precision(.fractionLength(0))))
            } else { ProgressView().controlSize(.small) }
            Text("You can close this. Acorn then sends the rest itself.").font(.acornCaption).foregroundStyle(AcornColor.inkSecondary).multilineTextAlignment(.center)
        }
        .padding(Space.xl)
    }

    // MARK: Form

    private var form: some View {
        ScrollView {
            LazyVStack(alignment: .leading, spacing: Space.l) {
                SharePreview(model: model)
                TextField("Add a note", text: $model.note, axis: .vertical)
                    .textFieldStyle(.plain).font(.acornBody).lineLimit(1...5)
                    .focused($noteFocused)
                    .padding(.horizontal, Space.m).padding(.vertical, Space.s + 3)
                    .acornSurface()
                    .accessibilityIdentifier("share.note")
                if model.chats.isEmpty {
                    if let p = model.listProblem {
                        VStack(alignment: .leading, spacing: Space.xs) {
                            Text("Your bots can't be loaded").font(.acornHeadline).foregroundStyle(AcornColor.ink)
                            Text(p).font(.acornCallout).foregroundStyle(AcornColor.inkSecondary)
                        }
                        .frame(maxWidth: .infinity, alignment: .leading).acornCard()
                    } else { SkeletonRows(count: 3) }
                } else { picker }
            }
            .padding(Space.l)
        }
        .scrollIndicators(.never)
        .scrollDismissesKeyboard(.interactively)
    }

    @ViewBuilder private var picker: some View {
        if model.chats.count > 7 {
            HStack(spacing: Space.s) {
                Image(systemName: "magnifyingglass").foregroundStyle(AcornColor.inkTertiary).accessibilityHidden(true)
                TextField("Search bots", text: $model.query).textFieldStyle(.plain).font(.acornBody).accessibilityIdentifier("share.search")
            }
            .padding(.horizontal, Space.m).padding(.vertical, Space.s + 1)
            .acornSurface(AcornColor.sunken)
        }
        if model.isOffline {
            Label("The server can't be reached. Acorn keeps what you send and delivers it later.", systemImage: "wifi.slash")
                .font(.acornCaption).foregroundStyle(AcornColor.inkSecondary).fixedSize(horizontal: false, vertical: true)
        }
        let s = model.sections
        if !s.recent.isEmpty { group(String(localized: "Recent"), s.recent) }
        if !s.others.isEmpty { group(s.recent.isEmpty ? String(localized: "Bots") : String(localized: "All Bots"), s.others) }
        if s.recent.isEmpty, s.others.isEmpty { Text("No bot with this name.").font(.acornCallout).foregroundStyle(AcornColor.inkSecondary).padding(.vertical, Space.s) }
    }

    private func group(_ title: String, _ chats: [GlanceChat]) -> some View {
        SettingsGroup(title) {
            ForEach(Array(chats.enumerated()), id: \.element.id) { i, c in
                if i > 0 { RowDivider(inset: 58) }
                let on = model.chosen == c.id
                Button { model.chosen = c.id } label: {
                    HStack(spacing: Space.m) {
                        ShareFace(chat: c, size: textScaled(34))
                        VStack(alignment: .leading, spacing: 1) {
                            Text(c.name).font(.acornBody.weight(.medium)).foregroundStyle(AcornColor.ink).lineLimit(1)
                            if !c.role.isEmpty { Text(c.role).font(.acornCaption).foregroundStyle(AcornColor.inkSecondary).lineLimit(1) }
                        }
                        Spacer(minLength: Space.s)
                        Image(systemName: on ? "checkmark.circle.fill" : "circle").font(.system(size: 19))
                            .foregroundStyle(on ? AcornColor.accent : AcornColor.hairlineStrong).accessibilityHidden(true)
                    }
                    .padding(.horizontal, Space.m).padding(.vertical, Space.s + 1)
                    .contentShape(Rectangle())
                }
                .buttonStyle(.acornRow)
                .accessibilityAddTraits(on ? .isSelected : [])
                .accessibilityIdentifier("share.chat.\(c.id)")
            }
        }
    }
}

/// A bot's face, or the first two of a group.
struct ShareFace: View {
    var chat: GlanceChat
    var size: CGFloat

    var body: some View {
        if chat.isGroup, chat.avatars.count > 1 {
            ZStack {
                BlobView(avatar: chat.avatars[1], animated: false).frame(width: size * 0.68, height: size * 0.68).offset(x: size * 0.16, y: size * 0.14)
                BlobView(avatar: chat.avatars[0], animated: false).frame(width: size * 0.68, height: size * 0.68).offset(x: -size * 0.16, y: -size * 0.14)
            }
            .frame(width: size, height: size)
        } else {
            BlobView(avatar: chat.avatars.first ?? Avatar(colors: AcornColor.blobPalettes[8], seed: 3), animated: false).frame(width: size, height: size)
        }
    }
}

/// What is shared: the text, the links, the files.
struct SharePreview: View {
    var model: ShareSheetModel

    var body: some View {
        let c = model.content
        VStack(alignment: .leading, spacing: Space.s) {
            ForEach(c.texts, id: \.self) { t in
                Text(t).font(.acornCallout).foregroundStyle(AcornColor.ink).lineLimit(4).frame(maxWidth: .infinity, alignment: .leading)
            }
            ForEach(c.links, id: \.self) { l in
                HStack(spacing: Space.s) {
                    Image(systemName: "link").foregroundStyle(AcornColor.accent).frame(width: textScaled(30), height: textScaled(30)).accessibilityHidden(true)
                    VStack(alignment: .leading, spacing: 1) {
                        if let t = l.title { Text(t).font(.acornCallout.weight(.medium)).foregroundStyle(AcornColor.ink).lineLimit(1) }
                        Text(l.url.absoluteString).font(.acornCaption).foregroundStyle(AcornColor.inkSecondary).lineLimit(1).truncationMode(.middle)
                    }
                }
            }
            ForEach(c.files) { f in
                HStack(spacing: Space.s) {
                    ShareThumb(file: f, url: model.url(of: f))
                    VStack(alignment: .leading, spacing: 1) {
                        Text(f.name).font(.acornCallout.weight(.medium)).foregroundStyle(AcornColor.ink).lineLimit(1).truncationMode(.middle)
                        Text(Int64(f.size), format: .byteCount(style: .file)).font(.acornCaption).foregroundStyle(AcornColor.inkSecondary)
                    }
                    Spacer(minLength: Space.s)
                    Button { model.remove(f) } label: { Image(systemName: "xmark") }.buttonStyle(.acornIcon()).accessibilityLabel("Remove \(f.name)")
                }
            }
            ForEach(c.problems, id: \.self) { p in
                Label(p, systemImage: "exclamationmark.triangle.fill").font(.acornCaption).foregroundStyle(AcornColor.rust).fixedSize(horizontal: false, vertical: true)
            }
            if c.isEmpty, c.problems.isEmpty { Text("Nothing to share. You can still write a note.").font(.acornCallout).foregroundStyle(AcornColor.inkSecondary) }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .acornCard()
        .accessibilityIdentifier("share.preview")
    }
}

/// A small picture of the file, made without loading all of it.
struct ShareThumb: View {
    var file: ShareFile
    var url: URL?
    @State private var image: CGImage?

    var body: some View {
        ZStack {
            if let image { Image(decorative: image, scale: 1).resizable().scaledToFill() } else {
                Image(systemName: symbol).font(.system(size: 14, weight: .semibold)).foregroundStyle(AcornColor.accent)
            }
        }
        .frame(width: textScaled(30), height: textScaled(30))
        .background(AcornColor.accentSoft)
        .clipShape(RoundedRectangle(cornerRadius: Radius.s, style: .continuous))
        .accessibilityHidden(true)
        .task(id: file.id) {
            guard file.isImage, let url else { return }
            image = await Task.detached { Self.small(url) }.value
        }
    }

    private var symbol: String {
        if file.isImage { return "photo" }
        if file.mimeType.hasPrefix("video/") { return "film" }
        if file.mimeType.hasPrefix("audio/") { return "waveform" }
        return "doc"
    }

    nonisolated static func small(_ url: URL) -> CGImage? {
        guard let source = CGImageSourceCreateWithURL(url as CFURL, [kCGImageSourceShouldCache: false] as CFDictionary) else { return nil }
        return CGImageSourceCreateThumbnailAtIndex(source, 0, [kCGImageSourceCreateThumbnailFromImageAlways: true, kCGImageSourceCreateThumbnailWithTransform: true,
                                                               kCGImageSourceThumbnailMaxPixelSize: 120] as CFDictionary)
    }
}

// MARK: - In the app

/// Shared things that wait, on the Inbox page.
struct WaitingShares: View {
    @Environment(AppModel.self) private var app

    var body: some View {
        if let hub = app.system, !hub.waiting.isEmpty {
            SettingsGroup(String(localized: "Shared, not sent yet")) {
                ForEach(Array(hub.waiting.enumerated()), id: \.element.id) { i, item in
                    if i > 0 { RowDivider(inset: 52) }
                    let busy = hub.sending.contains(item.id)
                    SettingsRow(icon: item.files.isEmpty ? "text.bubble" : "paperclip", iconTint: item.isWaiting ? AcornColor.accent : AcornColor.rust, title: item.title,
                                subtitle: String(localized: "To \(item.chatName)") + " · " + (busy ? String(localized: "Sending…") : item.problem?.message ?? String(localized: "Waits for the server"))) {
                        if busy { ProgressView().controlSize(.small) } else {
                            HStack(spacing: Space.xs) {
                                Button("Send") { Task { await hub.send(item.id) } }.buttonStyle(.acornSecondary(small: true)).accessibilityLabel("Send to \(item.chatName)")
                                Button { hub.discard(item.id) } label: { Image(systemName: "trash") }.buttonStyle(.acornIcon()).accessibilityLabel("Delete")
                            }
                        }
                    }
                }
            }
            .transition(.reveal)
            .accessibilityIdentifier("inbox.shares")
        }
    }
}
