import SwiftUI
import UniformTypeIdentifiers
#if os(iOS)
import PhotosUI
#endif

/// What is being written. The app model keeps it, so that a closed sheet or a
/// failed send loses nothing.
struct FeedbackDraft: Equatable {
    var kind = FeedbackReport.Kind.problem
    var text = ""
    var contact = ""
    /// A JPEG that is ready to send.
    var picture: Data?
    /// What the user has read and added.
    var diagnostics: String?

    var canSend: Bool {
        let n = text.trimmingCharacters(in: .whitespacesAndNewlines).count
        return n > 0 && n <= FeedbackReport.maxText
    }

    func report(_ about: FeedbackReport.About) -> FeedbackReport {
        let contact = contact.trimmingCharacters(in: .whitespacesAndNewlines)
        return FeedbackReport(kind: kind, text: text.trimmingCharacters(in: .whitespacesAndNewlines), contact: contact.isEmpty ? nil : contact, app: about, picture: picture, diagnostics: diagnostics)
    }
}

extension FeedbackReport.Kind {
    var title: String {
        switch self {
        case .problem: String(localized: "Problem")
        case .idea: String(localized: "Idea")
        case .praise: String(localized: "I Like This")
        }
    }

    var question: String {
        switch self {
        case .problem: String(localized: "What happened, and what did you expect?")
        case .idea: String(localized: "What would make Acorn better?")
        case .praise: String(localized: "What do you like?")
        }
    }
}

/// "Send Feedback": a few words to the makers of Acorn, without an account.
struct FeedbackSheet: View {
    var sender = FeedbackSender.current
    @Environment(AppModel.self) private var app
    @Environment(\.dismiss) private var dismiss
    @State private var sending = false
    @State private var sent = false
    @State private var error: AcornError?
    @State private var picking = false
    @State private var showsDiagnostics = false
    #if os(iOS)
    @State private var photo: PhotosPickerItem?
    #endif
    @FocusState private var writing: Bool

    init(sender: FeedbackSender = .current, sent: Bool = false, error: AcornError? = nil) {
        self.sender = sender
        _sent = State(initialValue: sent)
        _error = State(initialValue: error)
    }

    private var root: AppModel { app.root }

    private var about: FeedbackReport.About {
        .current(server: root.store?.serverInfo?.version)
    }

    var body: some View {
        if sent {
            SheetScaffold(String(localized: "Send Feedback"), size: Self.size, cancelTitle: nil, confirm: SheetConfirm(String(localized: "Done")) { dismiss() }) { thanks }
        } else {
            SheetScaffold(String(localized: "Send Feedback"), size: Self.size, confirm: SheetConfirm(sending ? String(localized: "Sending…") : String(localized: "Send"), disabled: sending || !root.feedbackDraft.canSend, action: send)) {
                ScrollView { form.padding(24) }
            }
        }
    }

    private static let size = CGSize(width: 500, height: 520)

    private var thanks: some View {
        VStack(spacing: 14) {
            AcornMark().frame(width: 84, height: 84)
            Text("Thank you!").font(.acornDisplay(26)).foregroundStyle(AcornColor.ink)
            Text("Your feedback was sent.").font(.acornBody).foregroundStyle(AcornColor.inkSecondary)
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity)
        .accessibilityElement(children: .combine)
        .accessibilityIdentifier("feedback.thanks")
    }

    @ViewBuilder private var form: some View {
        @Bindable var root = root
        let draft = root.feedbackDraft
        VStack(alignment: .leading, spacing: 16) {
            // On top: below, it could be out of sight.
            if let error { ErrorMessageView(error).transition(.reveal) }
            SegmentedChoice(String(localized: "Kind of feedback"), selection: $root.feedbackDraft.kind, options: FeedbackReport.Kind.allCases) { $0.title }
            // Return makes a new line here; it does not send.
            TextEditor(text: $root.feedbackDraft.text)
                .font(.acornBody).scrollContentBackground(.hidden)
                .focused($writing)
                .frame(height: textScaled(130))
                .overlay(alignment: .topLeading) {
                    if draft.text.isEmpty {
                        Text(draft.kind.question).font(.acornBody).foregroundStyle(AcornColor.inkTertiary)
                            .padding(.leading, 5).padding(.top, PlatformTouch.isTouch ? 8 : 0)
                            .allowsHitTesting(false).accessibilityHidden(true)
                    }
                }
                .padding(10)
                .acornField(isFocused: writing, radius: Radius.l)
                .accessibilityLabel(draft.kind.question)
                .accessibilityIdentifier("feedback.text")
            if draft.text.count > FeedbackReport.maxText {
                Text("That is \(draft.text.count - FeedbackReport.maxText) characters too long.").font(.acornCaption).foregroundStyle(AcornColor.rust)
            }
            picture(draft.picture)
            diagnostics(draft)
            SettingsGroup(footer: (draft.diagnostics == nil ? String(localized: "Sent with it: \(about.line).") : String(localized: "Sent with it: \(about.line), and the diagnostics."))
                + " " + String(localized: "No chats, no names, and not the address of your server.")) {
                LabeledField(String(localized: "Reply to")) {
                    TextField("Reply to", text: $root.feedbackDraft.contact, prompt: Text("Name or email (optional)").foregroundStyle(AcornColor.inkTertiary)).textFieldStyle(.plain).font(.acornBody).autocorrectionDisabled()
                        #if os(iOS)
                        .textInputAutocapitalization(.never)
                        #endif
                        .accessibilityIdentifier("feedback.contact")
                }
            }
        }
        .animation(Motion.standard, value: error)
        .animation(Motion.standard, value: draft.picture)
        .animation(Motion.standard, value: draft.diagnostics)
        .sheet(isPresented: $showsDiagnostics) {
            DiagnosticsSheet(text: draft.diagnostics, isAdded: draft.diagnostics != nil) { root.feedbackDraft.diagnostics = $0 }
        }
        .onAppear { writing = true }
        #if os(macOS)
        .onDisappear { if !root.showsFeedback { root.feedbackWindow = nil } }
        #endif
        .dropDestination(for: URL.self) { urls, _ in
            guard let url = urls.first(where: \.isFileURL) else { return false }
            add(url)
            return true
        }
        #if os(iOS)
        .photosPicker(isPresented: $picking, selection: $photo, matching: .images)
        .onChange(of: photo) {
            guard let photo else { return }
            self.photo = nil
            Task { add(try? await photo.loadTransferable(type: Data.self)) }
        }
        #else
        .fileImporter(isPresented: $picking, allowedContentTypes: [.image]) { if case .success(let url) = $0 { add(url) } }
        #endif
    }

    @ViewBuilder private func picture(_ data: Data?) -> some View {
        if let data, let image = ImageMarkup.decode(data, maxSide: 1000) {
            VStack(alignment: .leading, spacing: 8) {
                let ratio = CGFloat(image.width) / CGFloat(max(image.height, 1))
                Image(decorative: image, scale: 1).resizable().aspectRatio(ratio, contentMode: .fit)
                    .frame(maxWidth: min(200 * ratio, CGFloat(image.width)))
                    .acornClipped(radius: Radius.m)
                    .accessibilityLabel("The picture that will be sent")
                HStack(spacing: 10) {
                    Text("Look for anything private before you send it.").font(.acornCaption).foregroundStyle(AcornColor.inkSecondary)
                    Spacer(minLength: 4)
                    Button("Remove") { root.feedbackDraft.picture = nil }.buttonStyle(.acornSecondary(small: true))
                }
            }
        } else {
            HStack(spacing: 10) {
                #if os(macOS)
                if let window = root.feedbackWindow {
                    Button("Add Picture of the Window", systemImage: "macwindow") { add(window) }
                        .buttonStyle(.acornSecondary(small: true)).accessibilityIdentifier("feedback.window")
                }
                #endif
                Button("Choose Picture…", systemImage: "photo") { picking = true }
                    .buttonStyle(.acornSecondary(small: true)).accessibilityIdentifier("feedback.picture")
            }
        }
    }

    /// Only a problem needs them, and only a server has them.
    @ViewBuilder private func diagnostics(_ draft: FeedbackDraft) -> some View {
        if draft.diagnostics != nil {
            HStack(spacing: 10) {
                Label("Diagnostics are added", systemImage: "checkmark.circle.fill").font(.acornCallout).foregroundStyle(AcornColor.inkSecondary)
                Spacer(minLength: 4)
                Button("Show") { showsDiagnostics = true }.buttonStyle(.acornSecondary(small: true)).accessibilityLabel("Show the diagnostics")
                Button("Remove") { root.feedbackDraft.diagnostics = nil }.buttonStyle(.acornSecondary(small: true)).accessibilityLabel("Remove the diagnostics")
            }
        } else if draft.kind == .problem, root.store != nil {
            Button("Add Diagnostics…", systemImage: "doc.text.magnifyingglass") { showsDiagnostics = true }
                .buttonStyle(.acornSecondary(small: true)).accessibilityIdentifier("feedback.diagnostics")
                .accessibilityHint("Shows a text about the state of the server before it is added")
        }
    }

    private func add(_ url: URL) {
        let open = url.startAccessingSecurityScopedResource()
        defer { if open { url.stopAccessingSecurityScopedResource() } }
        add(try? Data(contentsOf: url))
    }

    private func add(_ data: Data?) {
        guard let jpeg = data.flatMap(Self.small) else {
            error = AcornError(code: "picture", message: String(localized: "Couldn't read that picture."), hint: String(localized: "Choose another one."))
            return
        }
        error = nil
        root.feedbackDraft.picture = jpeg
    }

    /// A new JPEG that fits. Drawing it again leaves out what cameras write
    /// into a file, such as the place.
    static func small(_ data: Data) -> Data? {
        for side in [2000, 1400, 900] {
            if let image = ImageMarkup.decode(data, maxSide: side), let jpeg = ImageMarkup.encode(image, jpeg: true), jpeg.count <= FeedbackReport.maxPicture { return jpeg }
        }
        return nil
    }

    private func send() {
        guard !sending, root.feedbackDraft.canSend else { return }
        sending = true
        error = nil
        let report = root.feedbackDraft.report(about)
        Task {
            do {
                try await sender.send(report)
                root.feedbackDraft = FeedbackDraft()
                Haptics.success()
                sent = true
            } catch {
                self.error = AcornError.from(error)
                Haptics.error()
            }
            sending = false
        }
    }
}

#if os(macOS)
/// A picture of Acorn's own window. An app may see its own windows without the
/// permission for screenshots.
enum WindowPicture {
    static func take() -> Data? {
        let shown = NSApp.windows.filter { $0.isVisible && $0.level == .normal }
        let front = NSApp.keyWindow ?? NSApp.mainWindow ?? shown.max { $0.frame.width * $0.frame.height < $1.frame.width * $1.frame.height }
        // Swift hides this function since macOS 15; its replacement answers
        // later, when the sheet already dims the window. If it ever goes, the
        // button goes too.
        guard let window = front?.sheetParent ?? front, window.windowNumber > 0,
              let symbol = dlsym(UnsafeMutableRawPointer(bitPattern: -2), "CGWindowListCreateImage") else { return nil }
        typealias Create = @convention(c) (CGRect, UInt32, UInt32, UInt32) -> Unmanaged<CGImage>?
        // Only this window (1 << 3), without its shadow (1).
        guard let image = unsafeBitCast(symbol, to: Create.self)(.null, 1 << 3, UInt32(window.windowNumber), 1)?.takeRetainedValue(), image.width > 1 else { return nil }
        return ImageMarkup.encode(image, jpeg: false)
    }
}
#endif

/// "Send Feedback" and the switch for the numbers, on the About page.
struct HelpAcornGroup: View {
    var numbers = UsageNumbers.shared
    @State private var writes = false
    @State private var showsNews = false

    var body: some View {
        SettingsGroup(String(localized: "Help Acorn")) {
            if ReleaseNotes.current != nil {
                SettingsRow(icon: AppAction.whatsNew.symbol, title: String(localized: "What's New"), subtitle: String(localized: "What changed in this version.")) {
                    Button("Read…") { showsNews = true }.buttonStyle(.acornSecondary(small: true)).accessibilityIdentifier("about.whatsNew")
                }
                .sheet(isPresented: $showsNews) { WhatsNewSheet() }
                RowDivider(inset: 52)
            }
            SettingsRow(icon: "bubble.left.and.exclamationmark.bubble.right", title: String(localized: "Send Feedback"), subtitle: String(localized: "Tell us what is broken, missing or good. You need no account.")) {
                Button("Write…") { writes = true }.buttonStyle(.acornSecondary(small: true)).accessibilityIdentifier("about.feedback")
            }
            if numbers.isAvailable {
                RowDivider(inset: 52)
                SettingsRow(icon: "chart.bar", title: String(localized: "Share anonymous numbers"), subtitle: String(localized: "Which version of Acorn, of the system, and which parts are in use. Never what you write or who you are.")) {
                    Toggle("Share anonymous numbers", isOn: Binding(get: { numbers.shares == true }, set: { numbers.share($0) }))
                        .labelsHidden().toggleStyle(.switch).tint(AcornColor.moss)
                }
            }
        }
        .multilineTextAlignment(.leading)
        .sheet(isPresented: $writes) { FeedbackSheet() }
    }
}

/// The question about the numbers, at the end of the first setup.
struct NumbersQuestion: View {
    var numbers = UsageNumbers.shared

    var body: some View {
        if numbers.asks {
            VStack(alignment: .leading, spacing: 10) {
                Text("May Acorn count you?").font(.acornBody.weight(.medium)).foregroundStyle(AcornColor.ink)
                Text("Anonymous numbers help to make it better: the version of Acorn, of the system, and which parts are in use. Never what you write or who you are. [What is sent](\(AcornRelease.guides.appendingPathComponent("PRIVACY.md").absoluteString))")
                    .font(.acornCallout).foregroundStyle(AcornColor.inkSecondary).tint(AcornColor.accent).fixedSize(horizontal: false, vertical: true)
                HStack(spacing: 10) {
                    Button("Yes, Count Me") { numbers.share(true) }.accessibilityIdentifier("numbers.yes")
                    Button("No, Thanks") { numbers.share(false) }.accessibilityIdentifier("numbers.no")
                }
                .buttonStyle(.acornSecondary(small: true))
            }
            .padding(14)
            .frame(maxWidth: 420, alignment: .leading)
            .acornSurface()
            .transition(.opacity)
        }
    }
}
