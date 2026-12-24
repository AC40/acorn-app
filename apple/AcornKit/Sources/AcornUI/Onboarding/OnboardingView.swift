import SwiftUI

@MainActor
@Observable
public final class OnboardingModel {
    public enum Step: Int, CaseIterable, Comparable, Sendable {
        case welcome, connect, brain, bot, done
        public static func < (a: Step, b: Step) -> Bool { a.rawValue < b.rawValue }
    }

    public var step: Step = .welcome { didSet { forward = step >= oldValue } }
    /// The last step change went on, not back. The next page comes in
    /// from the right, or from the left after Back.
    public private(set) var forward = true
    public var serverText = ""
    public var code = ""
    public var autoConnect = false
    public var connecting = false
    public var error: AcornError?
    public var server: ServerInfo?
    /// Brain chosen for the first bot.
    public var brain: Brain?
    public var createdBot: Bot?
    /// The code came with a link and has too many letters for the six boxes.
    var hasLinkCode: Bool { code.count > 6 && DeepLink.pairingCode(code) != nil }

    public init() {}
}

/// Welcome → connect → choose a brain → first bot → done.
public struct OnboardingView: View {
    @Environment(AppModel.self) private var app

    public init() {}

    public var body: some View {
        let model = app.onboarding
        ZStack {
            OnboardingBackground()
            VStack(spacing: 0) {
                header(model.step)
                Group {
                    switch model.step {
                    case .welcome: WelcomeStep()
                    case .connect: ConnectStep()
                    case .brain: BrainStep()
                    case .bot: FirstBotStep()
                    case .done: DoneStep()
                    }
                }
                .frame(maxWidth: 560)
                .frame(maxWidth: .infinity, maxHeight: .infinity)
                // The new page comes in 24 points from the side it lies on
                // and the old one only fades, faster. Moving both pages by the
                // width of the window, with a bounce, was heavy and slow.
                .transition(.asymmetric(
                    insertion: Motion.reduced ? .opacity : .opacity.combined(with: .offset(x: model.forward ? 24 : -24)),
                    removal: .opacity.animation(Motion.exit)))
                .id(model.step)
            }
        }
        .animation(Motion.gentle(Motion.page), value: model.step)
    }

    /// The dots and the way to say that something is wrong, in a row of their
    /// own: above the page, never on it. A phone has no room for the dots in
    /// the middle when the text is large.
    private func header(_ step: OnboardingModel.Step) -> some View {
        let dots = step > .welcome && step < .done
        return HStack(spacing: 12) {
            #if os(iOS)
            if dots { StepDots(step: step) }
            #endif
            Spacer(minLength: 0)
            Button("Send Feedback") { app.showsFeedback = true }
                .buttonStyle(.acornLink(.acornCallout))
                .accessibilityIdentifier("onboarding.feedback")
        }
        #if os(macOS)
        .overlay { if dots { StepDots(step: step) } }
        #endif
        .padding(.horizontal, 28).padding(.top, 14)
    }
}

struct OnboardingBackground: View {
    var body: some View {
        ZStack {
            AcornColor.canvas
            RadialGradient(colors: [AcornColor.accent.opacity(0.10), .clear], center: .topLeading, startRadius: 0, endRadius: 700)
            RadialGradient(colors: [AcornColor.moss.opacity(0.08), .clear], center: .bottomTrailing, startRadius: 0, endRadius: 600)
        }
        .ignoresSafeArea()
    }
}

struct StepDots: View {
    var step: OnboardingModel.Step
    var body: some View {
        HStack(spacing: 6) {
            ForEach([OnboardingModel.Step.connect, .brain, .bot], id: \.self) { s in
                Capsule().fill(s <= step ? AcornColor.accent : AcornColor.hairlineStrong).frame(width: s == step ? 22 : 7, height: 7)
            }
        }
        .animation(Motion.quick, value: step)
        .accessibilityLabel("Step \(step.rawValue) of 3")
    }
}

// MARK: - Welcome

struct WelcomeStep: View {
    @Environment(AppModel.self) private var app
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    @State private var appeared = false

    var body: some View {
        // Large text does not fit a small phone: then the page scrolls.
        ViewThatFits(in: .vertical) {
            page
            ScrollView { page }.scrollBounceBehavior(.basedOnSize)
        }
        .onAppear { appeared = true }
    }

    private var page: some View {
        VStack(spacing: 22) {
            Spacer()
            ZStack {
                ForEach(0..<3, id: \.self) { i in
                    BlobView(avatar: Avatar(colors: AcornColor.blobPalettes[[0, 2, 1][i]], seed: [11, 29, 47][i], shape: ["fox", "owl", "whale"][i]), mood: .idle, breathes: true)
                        .frame(width: 70, height: 70)
                        .offset(x: [-96, 96, 0][i], y: [34, 30, -84][i])
                        // Seen once: the one place with a bounce. Under
                        // Reduce Motion they only fade in.
                        .scaleEffect(appeared || reduceMotion ? 1 : 0.5)
                        .opacity(appeared ? 1 : 0)
                        .animation(reduceMotion ? Motion.fade : .spring(duration: 0.6, bounce: 0.35).delay(0.15 + Double(i) * 0.07), value: appeared)
                }
                AcornMark().frame(width: 120, height: 120)
                    .scaleEffect(appeared || reduceMotion ? 1 : 0.8)
                    .animation(reduceMotion ? nil : .spring(duration: 0.5, bounce: 0.3), value: appeared)
            }
            .frame(height: 230)
            VStack(spacing: 10) {
                Text("Welcome to Acorn").font(.acornDisplay(36))
                Text("A home for your bots. Each one has its own computer, memory and routines, and works for you around the clock, with any brain you like.")
                    .font(.system(size: 15.5))
                    .foregroundStyle(AcornColor.inkSecondary)
                    .multilineTextAlignment(.center)
                    .fixedSize(horizontal: false, vertical: true)
                    .frame(maxWidth: 440)
            }
            Spacer()
            Button {
                app.onboarding.step = .connect
            } label: {
                Text("Get Started").frame(maxWidth: 280)
            }
            .buttonStyle(.acornPrimary)
            .keyboardShortcut(.defaultAction)
            .accessibilityIdentifier("onboarding.start")
            Text("Acorn needs a server: a computer of yours that stays on, or one that somebody runs for you. [How to set one up](\(AcornRelease.guides.appendingPathComponent("SELF-HOSTING.md").absoluteString))")
                .font(.acornCaption).foregroundStyle(AcornColor.inkTertiary).multilineTextAlignment(.center)
                .tint(AcornColor.accent)
                .fixedSize(horizontal: false, vertical: true)
                .frame(maxWidth: 440)
                .padding(.bottom, 28)
        }
        .padding(.horizontal, 28)
    }
}

// MARK: - Connect

struct ConnectStep: View {
    @Environment(AppModel.self) private var app
    @FocusState private var focus: Field?
    @State private var showsScanner = false

    enum Field { case server, code }

    #if os(iOS)
    @Environment(\.dynamicTypeSize) private var typeSize
    /// At the largest text sizes the buttons need more room than the keyboard
    /// leaves: they lie in the page then, under the fields.
    private var buttonsInPage: Bool { typeSize.isAccessibilitySize }
    @State private var short = false
    /// A small phone: the heading is small there from the start, so that both
    /// fields are seen above the buttons when the keyboard is up.
    private var tight: Bool { short && !typeSize.isAccessibilitySize }

    private var phoneButtons: some View {
        VStack(spacing: 12) {
            connectButton.frame(maxWidth: .infinity)
            // Side by side where both fit in one line, else one under the other.
            ViewThatFits(in: .horizontal) {
                HStack { scanButton.lineLimit(1).fixedSize(); Spacer(); backButton.lineLimit(1).fixedSize() }
                VStack(alignment: .leading, spacing: 12) { scanButton; backButton }.frame(maxWidth: .infinity, alignment: .leading)
            }
        }
    }

    private var scanButton: some View {
        Button { showsScanner = true } label: { Label("Scan QR Code", systemImage: "qrcode.viewfinder") }
            .buttonStyle(.acornSecondary)
    }

    private var backButton: some View {
        Button("Back") { app.onboarding.step = .welcome }.buttonStyle(.plain).foregroundStyle(AcornColor.inkSecondary)
    }
    #endif

    #if os(macOS)
    private let tight = false
    #endif

    var body: some View {
        @Bindable var model = app.onboarding
        // The bar with the buttons is drawn with this view: without a read
        // here it kept saying "Connecting…" next to the error.
        let _ = model.connecting
        ScrollViewReader { page in
        ScrollView {
        VStack(alignment: .leading, spacing: tight ? 14 : 22) {
            if !tight { Spacer(minLength: 20) }
            VStack(alignment: .leading, spacing: 8) {
                if !tight { Image(systemName: "server.rack").font(.system(size: 26)).foregroundStyle(AcornColor.accent) }
                // With an error the small phone has no room for the title too.
                if !tight || model.error == nil {
                    Text("Connect to your server").font(.acornDisplay(tight ? 22 : 30))
                }
                // On a small phone what went wrong takes the place of the
                // hint: under the code it was behind the buttons.
                if tight, let error = model.error {
                    ErrorMessageView(error).transition(.opacity)
                } else {
                    Text("Enter its address and the 6-digit code that `acorn pair` shows on the server. Did you get a link? Paste it as the address.")
                        .font(.acornBody).foregroundStyle(AcornColor.inkSecondary)
                        .fixedSize(horizontal: false, vertical: true)
                }
            }
            VStack(alignment: .leading, spacing: 8) {
                Text("Server address").acornSectionLabel()
                TextField("my-server:7777", text: $model.serverText)
                    .textFieldStyle(.plain)
                    .font(.system(size: 16, design: .monospaced))
                    .padding(12)
                    .acornSurface(radius: Radius.m, stroke: focus == .server ? AcornColor.accent : AcornColor.hairline)
                    .autocorrectionDisabled()
                    #if os(iOS)
                    .textInputAutocapitalization(.never)
                    .keyboardType(.URL)
                    #endif
                    .focused($focus, equals: .server)
                    .onSubmit { focus = .code }
                    .onChange(of: model.serverText) { _, text in takeLink(text) }
                    .accessibilityIdentifier("onboarding.server")
            }
            VStack(alignment: .leading, spacing: 8) {
                Text("Pairing code").acornSectionLabel()
                if model.hasLinkCode {
                    HStack {
                        Label("From your link", systemImage: "link").font(.acornBody).foregroundStyle(AcornColor.ink)
                        Spacer()
                        Button("Enter a Code Instead") { model.code = "" }.buttonStyle(.acornSecondary(small: true))
                    }
                    .padding(12)
                    .acornSurface(radius: Radius.m)
                } else {
                    PairingCodeField(code: $model.code)
                        .focused($focus, equals: .code)
                        .onSubmit(connect)
                }
            }
            .id(Field.code)
            if !tight, let error = model.error {
                ErrorMessageView(error).transition(.opacity).id("error")
            }
            #if os(iOS)
            if buttonsInPage { phoneButtons }
            #else
            HStack(spacing: 12) {
                connectButton
                Spacer()
                Button("Back") { model.step = .welcome }.buttonStyle(.plain).foregroundStyle(AcornColor.inkSecondary)
            }
            #endif
        }
        .padding(.horizontal, 28).padding(.top, tight ? 8 : 28).padding(.bottom, tight ? 20 : 28)
        }
        .scrollBounceBehavior(.basedOnSize)
        .scrollDismissesKeyboard(.interactively)
        #if os(iOS)
        // On a small phone, or with large text, the keyboard and the buttons
        // leave little room: the code (and what went wrong) must be in it.
        // The code field is not a plain text field, so iOS does not do it.
        .task(id: focus) {
            guard focus == .code else { return }
            try? await Task.sleep(for: .milliseconds(350)) // the keyboard comes up
            guard !Task.isCancelled else { return }
            withAnimation(Motion.gentle(Motion.page)) { page.scrollTo(Field.code, anchor: .bottom) }
        }
        .onChange(of: model.error != nil) { _, failed in
            guard failed else { return }
            withAnimation(Motion.gentle(Motion.page)) {
                if tight { page.scrollTo(Field.code, anchor: .bottom) } else { page.scrollTo("error", anchor: .bottom) }
            }
        }
        #endif
        }
        #if os(iOS)
        // The buttons stay above the keyboard: in the page they were under it.
        .safeAreaBar(edge: .bottom) {
            if !buttonsInPage { phoneButtons.padding(.horizontal, 28).padding(.top, 8).padding(.bottom, 10) }
        }
        // The page's height without the keyboard: 703 points on a 375-point
        // iPhone, 753 on a 402-point one, 835 on the largest. Only the last
        // has room for the large heading, both fields and an error.
        .background {
            Color.clear
                .onGeometryChange(for: Bool.self) { $0.size.height < 770 } action: { short = $0 }
                .ignoresSafeArea(.keyboard)
        }
        #endif
        .onAppear {
            focus = model.serverText.isEmpty ? .server : .code
            if model.autoConnect { model.autoConnect = false; connect() }
        }
        #if os(iOS)
        .sheet(isPresented: $showsScanner) {
            QRScannerSheet { url in
                showsScanner = false
                app.handle(url: url)
                if app.onboarding.autoConnect { app.onboarding.autoConnect = false; connect() }
            }
        }
        #endif
    }

    private var connectButton: some View {
        Button(action: connect) {
            HStack(spacing: 8) {
                if app.onboarding.connecting { ProgressView().controlSize(.small).tint(AcornColor.onAccent) }
                Text(app.onboarding.connecting ? "Connecting…" : "Connect")
            }
            .frame(minWidth: 140)
            #if os(iOS)
            .frame(maxWidth: .infinity)
            #endif
        }
        .buttonStyle(.acornPrimary)
        .disabled(!canConnect || app.onboarding.connecting)
        .keyboardShortcut(.defaultAction)
        .accessibilityIdentifier("onboarding.connect")
    }

    var canConnect: Bool {
        ServerAddress.normalize(app.onboarding.serverText) != nil && DeepLink.pairingCode(app.onboarding.code) != nil
    }

    /// A link from `acorn pair --link` in the address field fills in both.
    private func takeLink(_ text: String) {
        guard let url = URL(string: text.trimmingCharacters(in: .whitespacesAndNewlines)), case .pair(let server, let code?) = DeepLink(url: url) else { return }
        app.onboarding.serverText = ServerAddress.display(server)
        app.onboarding.code = code
    }

    func connect() {
        let model = app.onboarding
        guard let code = DeepLink.pairingCode(model.code), let url = ServerAddress.normalize(model.serverText) else { return }
        model.connecting = true
        model.error = nil
        Task {
            do {
                let response = try await app.pair(server: url, code: code)
                model.server = response.server
                Haptics.success()
                // A second device on a set-up server can skip straight to the end.
                let bots = (try? await app.store?.api.bots()) ?? []
                model.step = bots.isEmpty ? .brain : .done
            } catch {
                withAnimation(Motion.gentle(Motion.standard)) {
                    model.error = AcornError.from(error)
                    model.connecting = false
                }
                Haptics.error()
            }
            model.connecting = false
        }
    }
}

/// Six boxes for the pairing code.
struct PairingCodeField: View {
    @Binding var code: String
    @FocusState private var focused: Bool
    /// What the hidden field holds. It is cut to six digits by hand: a binding
    /// that only drops the rest left it in the field, and delete seemed dead.
    @State private var text = ""

    var body: some View {
        ZStack {
            TextField("", text: $text)
                .onChange(of: text) { _, new in
                    let digits = String(new.filter(\.isNumber).prefix(6))
                    if digits != new { text = digits }
                    if digits != code { code = digits }
                }
                .onChange(of: code, initial: true) { _, new in if new != text { text = new } }
                .focused($focused)
                .foregroundStyle(.clear)
                .tint(.clear)
                .opacity(0.011)
                #if os(iOS)
                .keyboardType(.numberPad)
                .textContentType(.oneTimeCode)
                #endif
                .accessibilityLabel("Pairing code")
                .accessibilityIdentifier("onboarding.code")
            HStack(spacing: 8) {
                ForEach(0..<6, id: \.self) { i in
                    let chars = Array(code)
                    Text(i < chars.count ? String(chars[i]) : "")
                        .font(.system(size: 24, weight: .semibold, design: .monospaced))
                        #if os(iOS)
                        // Narrower boxes on a 375-point phone, where six of 46 overflowed.
                        .frame(maxWidth: 46).frame(height: 56)
                        #else
                        .frame(width: 46, height: 56)
                        #endif
                        .acornSurface(radius: Radius.m, stroke: focused && i == min(chars.count, 5) ? AcornColor.accent : AcornColor.hairline, lineWidth: focused && i == min(chars.count, 5) ? 2 : 1)
                    if i == 2 { Text("–").foregroundStyle(AcornColor.inkTertiary) }
                }
            }
            .allowsHitTesting(false)
        }
        .contentShape(Rectangle())
        .onTapGesture { focused = true }
    }
}

// MARK: - Brain

struct BrainStep: View {
    @Environment(AppModel.self) private var app
    @State private var signingIn: AgentInfo?
    @State private var keyFor: String?
    @State private var keyKind: ProviderKind = .anthropic

    var body: some View {
        if let store = app.store {
            content(store).environment(store)
        }
    }

    func content(_ store: AcornStore) -> some View {
        let ready = store.brains.agents + []
        return ScrollView {
            VStack(alignment: .leading, spacing: 20) {
                VStack(alignment: .leading, spacing: 8) {
                    Image(systemName: "brain").font(.system(size: 26)).foregroundStyle(AcornColor.plum)
                    Text("Choose a brain").font(.acornDisplay(30))
                    Text("Your bots can think with an agent you already pay for, or with an API key. You can switch any time.")
                        .font(.acornBody).foregroundStyle(AcornColor.inkSecondary)
                }
                if !ready.isEmpty || !store.brains.providers.isEmpty {
                    SettingsGroup("Ready") {
                        ForEach(Array((store.brains.agents.map { Brain.acp($0.id, model: $0.models.first?.id) } + store.brains.providers.map { Brain.api($0.id, model: $0.models.first?.id) }).enumerated()), id: \.offset) { idx, brain in
                            if idx > 0 { RowDivider(inset: 52) }
                            Button {
                                app.onboarding.brain = brain
                                Haptics.selection()
                            } label: {
                                let selected = app.onboarding.brain?.sourceId == brain.sourceId
                                HStack(spacing: Space.m) {
                                    BrainSourceIcon(brain: brain, size: 28)
                                    VStack(alignment: .leading, spacing: 2) {
                                        Text(store.sourceName(for: brain)).font(.acornBody).foregroundStyle(AcornColor.ink)
                                        if let model = store.modelName(for: brain) {
                                            Text(model).font(.acornCaption).foregroundStyle(AcornColor.inkSecondary)
                                        }
                                    }
                                    Spacer(minLength: Space.s)
                                    Image(systemName: selected ? "checkmark.circle.fill" : "circle")
                                        .font(.system(size: 18))
                                        .foregroundStyle(selected ? AcornColor.accent : AcornColor.inkTertiary)
                                        .contentTransition(.symbolEffect(.replace))
                                }
                                .padding(.horizontal, Space.m).padding(.vertical, 10)
                                .contentShape(Rectangle())
                            }
                            .buttonStyle(.acornRow)
                        }
                    }
                }
                AgentsAndKeysView()
                HStack {
                    Button("Back") { app.onboarding.step = .connect }.buttonStyle(.plain).foregroundStyle(AcornColor.inkSecondary)
                    Spacer()
                    Button("Continue") {
                        if app.onboarding.brain == nil {
                            app.onboarding.brain = store.brains.agents.first.map { .acp($0.id, model: $0.models.first?.id) }
                                ?? store.brains.providers.first.map { .api($0.id, model: $0.models.first?.id) }
                        }
                        app.onboarding.step = .bot
                    }
                    .buttonStyle(.acornPrimary)
                    .disabled(store.brains.agents.isEmpty && store.brains.providers.isEmpty)
                    .keyboardShortcut(.defaultAction)
                    .accessibilityIdentifier("onboarding.brain.continue")
                }
            }
            .padding(28)
        }
        .task {
            await store.refreshAgents()
            if app.onboarding.brain == nil {
                app.onboarding.brain = store.brains.agents.first.map { .acp($0.id, model: $0.models.first?.id) }
                    ?? store.brains.providers.first.map { .api($0.id, model: $0.models.first?.id) }
            }
        }
    }
}

// MARK: - First bot

struct FirstBotStep: View {
    @Environment(AppModel.self) private var app
    #if os(iOS)
    @Environment(\.horizontalSizeClass) private var sizeClass
    private var isCompact: Bool { sizeClass == .compact }
    #else
    private let isCompact = false
    #endif
    @State private var name = ""
    @State private var role = ""
    @State private var instructions = ""
    @State private var avatar = Avatar(colors: AcornColor.blobPalettes[0], seed: 4242, shape: "fox")
    @State private var template: BotTemplate?
    @State private var creating = false
    @State private var error: AcornError?

    var body: some View {
        if let store = app.store {
            content(store).environment(store)
        }
    }

    func content(_ store: AcornStore) -> some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 20) {
                VStack(alignment: .leading, spacing: 8) {
                    Text("Make your first bot").font(.acornDisplay(30))
                    Text("Start from a role or from scratch. You can change everything later.")
                        .font(.acornBody).foregroundStyle(AcornColor.inkSecondary)
                }
                if !store.templates.isEmpty {
                    LazyVGrid(columns: [GridItem(.adaptive(minimum: 160), spacing: 10)], spacing: 10) {
                        ForEach(store.templates) { t in
                            Button { apply(t) } label: { TemplateCard(template: t, selected: template?.id == t.id) }.buttonStyle(.acornTile(Radius.l))
                        }
                    }
                }
                // iPhone: the editor above the fields (side by side squeezed the name to "Rese…").
                let editorLayout = isCompact
                    ? AnyLayout(VStackLayout(alignment: .center, spacing: 18))
                    : AnyLayout(HStackLayout(alignment: .top, spacing: 20))
                editorLayout {
                    BlobEditor(avatar: $avatar, size: 110).frame(width: 290)
                    VStack(alignment: .leading, spacing: 10) {
                        TextField("Name", text: $name, prompt: Text("Pip"))
                            .textFieldStyle(.plain).font(.acornDisplay(24))
                            .padding(10)
                            .acornSurface(radius: Radius.m)
                            .accessibilityIdentifier("onboarding.botName")
                        TextField("Role", text: $role, prompt: Text("My personal assistant"), axis: .vertical)
                            .textFieldStyle(.plain).font(.acornBody).lineLimit(2...3)
                            .padding(10)
                            .acornSurface(radius: Radius.m)
                        if let brain = app.onboarding.brain {
                            HStack(spacing: 6) {
                                Text("Thinks with").font(.acornCaption).foregroundStyle(AcornColor.inkSecondary)
                                BrainChipLabel(brain: brain)
                            }
                        }
                    }
                }
                if let error { ErrorMessageView(error) }
                HStack {
                    Button("Back") { app.onboarding.step = .brain }.buttonStyle(.plain).foregroundStyle(AcornColor.inkSecondary)
                    Spacer()
                    Button(action: { create(store) }) {
                        HStack(spacing: 8) {
                            if creating { ProgressView().controlSize(.small) }
                            Text("Create \(name.isEmpty ? "Bot" : name)")
                        }
                    }
                    .buttonStyle(.acornPrimary)
                    .disabled(name.trimmingCharacters(in: .whitespaces).isEmpty || creating)
                    .keyboardShortcut(.defaultAction)
                    .accessibilityIdentifier("onboarding.createBot")
                }
            }
            .padding(28)
        }
        .task {
            await store.loadTemplates()
            if template == nil, name.isEmpty, let first = store.templates.first { apply(first) }
        }
    }

    func apply(_ t: BotTemplate) {
        Haptics.selection()
        withAnimation(Motion.gentle(Motion.standard)) {
            template = t
            if name.isEmpty || store(isTemplateName: name) { name = t.name }
            role = t.role
            instructions = t.instructions
            avatar = t.avatar
        }
    }

    func store(isTemplateName n: String) -> Bool { app.store?.templates.contains { $0.name == n } ?? false }

    func create(_ store: AcornStore) {
        creating = true
        error = nil
        Task {
            do {
                let bot = try await store.createBot(BotInput(name: name.trimmingCharacters(in: .whitespaces), role: role, avatar: avatar,
                                                             instructions: instructions, brain: app.onboarding.brain, permissions: template?.permissions))
                for r in template?.suggestedRoutines ?? [] {
                    var input = r
                    input.botId = bot.id
                    _ = try? await store.saveRoutine(id: nil, input)
                }
                app.onboarding.createdBot = bot
                Haptics.success()
                app.onboarding.step = .done
            } catch {
                self.error = AcornError.from(error)
                Haptics.error()
            }
            creating = false
        }
    }
}

struct TemplateCard: View {
    var template: BotTemplate
    var selected: Bool
    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            BlobView(avatar: template.avatar, animated: selected, breathes: true).frame(width: 40, height: 40)
            Text(template.name).font(.acornCallout.weight(.semibold)).foregroundStyle(AcornColor.ink)
            Text(template.role).font(.acornCaption).foregroundStyle(AcornColor.inkSecondary).lineLimit(3)
                .fixedSize(horizontal: false, vertical: true)
        }
        .padding(12)
        .frame(maxWidth: .infinity, minHeight: 132, alignment: .topLeading)
        .contentShape(RoundedRectangle(cornerRadius: Radius.l, style: .continuous))
        .acornSurface(selected ? AcornColor.accentSoft : AcornColor.surface, stroke: selected ? AcornColor.accent : AcornColor.hairline, lineWidth: selected ? 1.5 : 1)
    }
}

// MARK: - Done

struct DoneStep: View {
    @Environment(AppModel.self) private var app
    @State private var bounce = false
    @State private var showsCalls = false

    /// Calls can be set up here, but nobody has to.
    private var offersCalls: Bool {
        guard let store = app.store, store.has(.voice) else { return false }
        return [.needsKey, .settingUp].contains(SpeechCenter.shared.status(store))
    }

    var body: some View {
        let bot = app.onboarding.createdBot
        VStack(spacing: 20) {
            Spacer()
            if let bot {
                BlobView(avatar: bot.avatar, mood: bounce ? .speaking : .idle, audioLevel: 0.5).frame(width: 150, height: 150)
                Text("Say hi to \(bot.name)").font(.acornDisplay(32))
                Text("\(bot.name) lives on \(app.onboarding.server?.name ?? "your server") now. Ask for anything: it can remember, schedule routines and work while you're away.")
                    .font(.acornBody).foregroundStyle(AcornColor.inkSecondary).multilineTextAlignment(.center).frame(maxWidth: 420)
                if offersCalls, let store = app.store {
                    Button { showsCalls = true } label: {
                        Label("Want to call \(bot.name), too? Set up calls", systemImage: "waveform").font(.acornCallout).foregroundStyle(AcornColor.accent)
                            .frame(minHeight: 32).contentShape(Rectangle())
                    }
                    .buttonStyle(.plain)
                    .accessibilityIdentifier("onboarding.calls")
                    .transition(.opacity)
                    .sheet(isPresented: $showsCalls) { CallSetupSheet(bot: bot).environment(store) }
                }
            } else {
                AcornMark().frame(width: 110, height: 110)
                Text("You're connected").font(.acornDisplay(32))
                Text("This device is paired with \(app.onboarding.server?.name ?? "your server").")
                    .font(.acornBody).foregroundStyle(AcornColor.inkSecondary).multilineTextAlignment(.center)
            }
            Spacer()
            NumbersQuestion()
            Button {
                if let bot { app.open(bot: bot.id) }
                app.isOnboarding = false
            } label: { Text(bot == nil ? "Open Acorn" : "Start Chatting").frame(maxWidth: 260) }
                .buttonStyle(.acornPrimary)
                .keyboardShortcut(.defaultAction)
                .accessibilityIdentifier("onboarding.finish")
            #if os(macOS)
            Button("Put Acorn on Your iPhone…") {
                app.isOnboarding = false
                app.openSettings(.init(.phone))
            }
            .buttonStyle(.acornSecondary)
            #endif
            Color.clear.frame(height: 12)
        }
        .padding(28)
        .animation(Motion.gentle(Motion.standard), value: offersCalls)
        .task { if let store = app.store, bot != nil { await SpeechCenter.shared.loadInfo(store) } }
        .onAppear {
            Haptics.success()
            bounce = true
            Task { try? await Task.sleep(for: .seconds(1.4)); bounce = false }
        }
    }
}
