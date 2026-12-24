import SwiftUI
import Testing
@testable import AcornUI
import AcornFixtures
import AcornKit

/// Whole screens rendered from fixtures, light and dark, at Mac and iPhone sizes.
/// Output goes to /tmp/acorn-snapshots/<platform>/ for visual review.
@MainActor
enum Stage {
    static func app(fresh: Bool = false) async -> AppModel {
        let store = Fixtures.store(fresh: fresh)
        await Fixtures.load(store)
        return AppModel(store: store)
    }

    static func onboarding(_ step: OnboardingModel.Step, app: AppModel) -> AppModel {
        app.isOnboarding = true
        app.onboarding.step = step
        return app
    }

    #if os(macOS)
    static let main = CGSize(width: 1240, height: 820)
    static let sheet = CGSize(width: 900, height: 680)
    #else
    static let main = CGSize(width: 402, height: 874)
    static let sheet = CGSize(width: 402, height: 874)
    #endif
}

@MainActor
@Suite("Screens", .serialized)
struct ScreenSnapshots {
    let p = Snapshot.platform

    @Test func threadPip() async {
        let app = await Stage.app()
        app.open(bot: "bot_pip")
        await Snapshot.record("\(p)-thread-pip", size: Stage.main, settle: 1.2) { root(app) }
    }

    @Test func threadScoutStreaming() async {
        let app = await Stage.app()
        app.open(bot: "bot_scout")
        app.showsInspector = false
        await Snapshot.record("\(p)-thread-scout", size: Stage.main, settle: 1.2) { root(app) }
    }

    @Test func threadFernError() async {
        let app = await Stage.app()
        app.open(bot: "bot_fern")
        app.showsInspector = false
        await Snapshot.record("\(p)-thread-fern", size: Stage.main, settle: 1.0) { root(app) }
    }

    @Test func inbox() async {
        let app = await Stage.app()
        app.selection = .inbox
        app.phoneTab = .inbox
        await Snapshot.record("\(p)-inbox", size: Stage.main, settle: 1.0) { root(app) }
    }

    @Test func routines() async {
        let app = await Stage.app()
        app.selection = .routines
        app.phoneTab = .library
        await Snapshot.record("\(p)-routines", size: Stage.main, settle: 1.0) { root(app) }
    }

    @Test func files() async {
        let app = await Stage.app()
        app.selection = .files
        app.phoneTab = .library
        await Snapshot.record("\(p)-files", size: Stage.main, settle: 1.0) { root(app) }
    }

    @Test func usage() async {
        let app = await Stage.app()
        #if os(macOS)
        app.selection = .usage
        await Snapshot.record("\(p)-usage", size: Stage.main, schemes: .both, settle: 1.4) { root(app) }
        #else
        await Snapshot.record("\(p)-usage", size: Stage.main, schemes: .both, settle: 1.4) {
            NavigationStack { UsageView() }.environment(app).environment(app.store!)
        }
        #endif
        // The whole page, tall enough to show the chart and the breakdown.
        #if os(macOS)
        let page = CGSize(width: 860, height: 1900)
        #else
        let page = CGSize(width: 402, height: 2300)
        #endif
        await Snapshot.record("\(p)-usage-page", size: page, schemes: .both, settle: 1.4) {
            NavigationStack { UsageView() }.environment(app).environment(app.store!)
        }
    }

    @Test func connections() async {
        let app = await Stage.app()
        app.selection = .connections
        app.phoneTab = .settings
        #if os(macOS)
        await Snapshot.record("\(p)-connections", size: Stage.main, settle: 1.0) { root(app) }
        #else
        await Snapshot.record("\(p)-connections", size: Stage.main, settle: 1.0) {
            NavigationStack { ConnectionsView(botId: nil, embedded: false) }.environment(app).environment(app.store!)
        }
        #endif
    }

    @Test func routineDetailAndEditor() async {
        let app = await Stage.app()
        let store = app.store!
        #if os(macOS)
        let size = CGSize(width: 580, height: 720)
        #else
        let size = Stage.sheet
        #endif
        await Snapshot.record("\(p)-routine-detail-webhook", size: size, settle: 1.0) {
            RoutineDetail(routineId: "rtn_morning").environment(app).environment(store)
        }
        await Snapshot.record("\(p)-routine-detail-watch", size: size, schemes: .light, settle: 1.0) {
            RoutineDetail(routineId: "rtn_health").environment(app).environment(store)
        }
        let health = store.routines.first { $0.id == "rtn_health" }
        await Snapshot.record("\(p)-routine-editor-triggers", size: CGSize(width: size.width, height: 1100), schemes: .light, settle: 0.8) {
            RoutineEditor(routine: health, botId: "bot_fern").environment(app).environment(store)
        }
    }

    /// The options of a routine: the editor with all of them on, the list
    /// with missed, paused and ended routines, and the examples.
    @Test func routineOptions() async {
        let app = await Stage.app()
        let store = app.store!
        #if os(macOS)
        let width: CGFloat = 560
        #else
        let width: CGFloat = 375
        #endif
        guard var full = store.routines.first(where: { $0.id == "rtn_morning" }) else { Issue.record("no routine"); return }
        full.triggers = [RoutineTrigger(schedule: .cron("0 8 * * *"))]
        full.options = RoutineOptions(brain: store.bot(full.botId)?.brain, beside: true, missed: .tell, endsAt: Date(timeIntervalSince1970: 1_900_000_000), maxRuns: 10)
        full.runCount = 3
        store.apply(.routineUpdated(full))
        await Snapshot.record("\(p)-routine-editor-options", size: CGSize(width: width, height: 1560), settle: 0.8) {
            RoutineEditor(routine: full, botId: full.botId).environment(app).environment(store)
        }
        await Snapshot.record("\(p)-routine-option-fields", size: CGSize(width: width, height: 760), settle: 0.8) {
            Form { RoutineOptionFields(options: .constant(full.options), botId: full.botId, scheduled: true, runCount: 3) }
                .formStyle(.grouped).scrollContentBackground(.hidden).background(AcornColor.canvas).environment(app).environment(store)
        }
        await Snapshot.record("\(p)-routine-examples", size: CGSize(width: width, height: 1100), schemes: .light, settle: 0.8) {
            RoutinesView(botId: "nobody").padding(16).background(AcornColor.canvas).environment(app).environment(store)
        }
        await Snapshot.record("\(p)-routine-detail-options", size: CGSize(width: width, height: 1000), schemes: .light, settle: 1.0) {
            RoutineDetail(routineId: full.id).environment(app).environment(store)
        }
    }

    @Test func connectionEditor() async {
        let app = await Stage.app()
        let size = CGSize(width: 560, height: 620)
        await Snapshot.record("\(p)-connection-add-empty", size: size, schemes: .light, settle: 0.8) {
            ConnectionEditor(template: nil, connection: nil).environment(app).environment(app.store!)
        }
        await Snapshot.record("\(p)-connection-add-url", size: size, settle: 0.8) {
            ConnectionEditor(template: nil, connection: nil, pasted: "https://mcp.executor.sh/mcp").environment(app).environment(app.store!)
        }
        await Snapshot.record("\(p)-connection-add-json", size: size, schemes: .light, settle: 0.8) {
            ConnectionEditor(template: nil, connection: nil, pasted: #"{"mcpServers": {"github": {"command": "npx", "args": ["-y", "@modelcontextprotocol/server-github"], "env": {"GITHUB_TOKEN": "ghp_example"}}}}"#)
                .environment(app).environment(app.store!)
        }
    }

    /// The thread with tool calls as one line, and with all extras hidden.
    @Test func threadDisplay() async {
        let key = ThreadDisplay.key
        let before = UserDefaults.standard.string(forKey: key)
        defer { UserDefaults.standard.set(before, forKey: key) }
        var display = ThreadDisplay()
        display.toolCalls = .line
        UserDefaults.standard.set(display.rawValue, forKey: key)
        let app = await Stage.app()
        app.open(bot: "bot_scout")
        app.showsInspector = false
        await Snapshot.record("\(p)-thread-tools-line", size: Stage.main, schemes: .dark, settle: 1.2) { root(app) }

        display.toolCalls = .hidden
        display.showsThinking = false
        display.summaryTime = false; display.summaryTools = false; display.summaryModel = false; display.summaryTokens = false
        UserDefaults.standard.set(display.rawValue, forKey: key)
        await Snapshot.record("\(p)-thread-tools-hidden", size: Stage.main, schemes: .dark, settle: 1.2) { root(app) }
        await Snapshot.record("\(p)-settings-appearance-minimal", size: Stage.sheet, schemes: .light, settle: 0.8) {
            NavigationStack { SettingsSectionView(.appearance) }.environment(app).environment(app.store!)
        }
    }

    /// The Quiet and Glass themes: a thread, a page, the theme picker.
    /// Glass is drawn over a stand-in for the desktop that shows through on screen.
    @Test func themes() async {
        let before = UserDefaults.standard.string(forKey: AcornTheme.key)
        defer {
            UserDefaults.standard.set(before, forKey: AcornTheme.key)
            AcornTheme.current = .acorn
        }
        for theme in [AcornTheme.quiet, .glass] {
            UserDefaults.standard.set(theme.rawValue, forKey: AcornTheme.key)
            AcornTheme.current = theme
            let app = await Stage.app()
            app.open(bot: "bot_pip")
            await Snapshot.record("\(p)-theme-\(theme.rawValue)-thread", size: Stage.main, settle: 1.2) { root(app) }
            app.selection = .connections
            await Snapshot.record("\(p)-theme-\(theme.rawValue)-connections", size: Stage.main, settle: 1.0) { root(app) }
            #if os(macOS)
            app.open(bot: "bot_scout")
            app.showsCommandPalette = true
            await Snapshot.record("\(p)-theme-\(theme.rawValue)-palette", size: Stage.main, schemes: .dark, settle: 1.2) { root(app) }
            app.showsCommandPalette = false
            #endif
            await Snapshot.record("\(p)-theme-\(theme.rawValue)-settings", size: Stage.sheet, settle: 0.8) {
                NavigationStack { SettingsSectionView(.appearance) }.environment(app).environment(app.store!)
            }
        }
    }

    #if os(macOS)
    @Test func shortcutsSheet() async {
        await Snapshot.record("\(p)-shortcuts", size: CGSize(width: 720, height: 620), settle: 0.6) { ShortcutsSheet() }
    }
    #endif

    /// The glow of a blob must fade out inside its frame, on a light and a dark ground.
    @Test func blobHalo() async {
        await Snapshot.record("\(p)-blob-halo", size: CGSize(width: 560, height: 260), settle: 0.6) {
            HStack(spacing: 30) {
                ForEach(Array(AcornColor.blobPalettes.prefix(3).enumerated()), id: \.offset) { i, palette in
                    BlobView(avatar: Avatar(colors: palette, seed: 40 + i * 13), mood: i == 2 ? .thinking : .idle, animated: false)
                        .frame(width: 150, height: 150)
                }
            }
            .padding(30)
        }
    }

    @Test func botList() async {
        let app = await Stage.app()
        app.phoneTab = .bots
        app.selection = .inbox
        await Snapshot.record("\(p)-home", size: Stage.main, settle: 1.0) { root(app) }
    }

    @Test func settingsSections() async {
        let app = await Stage.app()
        for section in [SettingsSection.server, .agents, .connections, .secrets, .rules, .appearance] {
            await Snapshot.record("\(p)-settings-\(section.rawValue)", size: Stage.sheet, schemes: section == .agents ? .both : .light, settle: 1.0) {
                NavigationStack { SettingsSectionView(section) }
                    .environment(app).environment(app.store!)
            }
        }
        #if os(iOS)
        app.phoneTab = .settings
        await Snapshot.record("\(p)-settings", size: Stage.main, settle: 1.0) { root(app) }
        #endif
    }

    @Test func channels() async {
        let app = await Stage.app()
        #if os(macOS)
        let size = CGSize(width: 760, height: 1900)
        #else
        let size = CGSize(width: 402, height: 2300)
        #endif
        await Snapshot.record("\(p)-settings-channels", size: size, schemes: .both, settle: 1.0) {
            NavigationStack { ScrollView { SettingsSectionView(.channels).padding(24) }.background(AcornColor.canvas) }
                .environment(app).environment(app.store!)
        }
        await Snapshot.record("\(p)-channels-email-sheet", size: Stage.sheet, schemes: .light, settle: 0.8) {
            EmailSetupSheet(channel: nil).environment(app).environment(app.store!)
        }
        await Snapshot.record("\(p)-channels-telegram-sheet", size: Stage.sheet, schemes: .light, settle: 0.8) {
            TelegramSetupSheet().environment(app).environment(app.store!)
        }
    }

    @Test func channelMessages() async {
        let app = await Stage.app()
        let now = Date(timeIntervalSince1970: 1_797_500_000)
        let d1 = UserMessageData(source: MessageSource(kind: .telegram, channelId: "chn_tg", from: "Sam"))
        let d2 = UserMessageData(source: MessageSource(kind: .email, channelId: "chn_mail", from: "Alice Example <alice@example.org>",
                                                       fromAddress: "alice@example.org", to: "bot@example.com", subject: "Invoice for November"))
        let tg = Item(id: "itm_tg", threadId: "thr_pip", seq: 1, kind: .userMessage, author: Author(type: .user), createdAt: now, status: .done,
                      text: "Can you check if the garage door is closed?", data: try? JSONValue(encoding: d1))
        let mail = Item(id: "itm_mail", threadId: "thr_pip", seq: 2, kind: .userMessage, author: Author(type: .user), createdAt: now, status: .done,
                        text: "Hi,\n\nplease send me the invoice for November as a PDF.\n\nThanks,\nAlice", data: try? JSONValue(encoding: d2))
        await Snapshot.record("\(p)-channel-messages", size: CGSize(width: Stage.main.width, height: 420), schemes: .both, settle: 0.5) {
            VStack(spacing: 18) {
                UserMessageView(item: tg, data: d1, bot: Fixtures.bot("pip"))
                UserMessageView(item: mail, data: d2, bot: Fixtures.bot("pip"))
            }
            .padding(24).frame(maxHeight: .infinity, alignment: .top).background(AcornColor.canvas)
            .environment(app).environment(app.store!)
        }
    }

    @Test func botSettings() async {
        let app = await Stage.app()
        for section in [BotSettingsSection.profile, .brain, .permissions, .routines, .memory] {
            await Snapshot.record("\(p)-botsettings-\(section.rawValue)", size: Stage.sheet, schemes: section == .permissions ? .both : .light, settle: 1.0) {
                BotSettingsView(botId: "bot_pip", section: section)
                    .environment(app).environment(app.store!)
            }
        }
    }

    @Test func brainPicker() async {
        let app = await Stage.app()
        let bot = app.store!.bot("pip")!
        await Snapshot.record("\(p)-brain-picker", size: CGSize(width: 500, height: 560), settle: 0.8) {
            BrainPicker(current: bot.brain) { _ in }
                .environment(app).environment(app.store!)
        }
        // Every logo in the bundle, to check them by eye.
        let names = ["claude-acp", "codex-acp", "gemini", "cursor", "github-copilot-cli", "opencode", "amp-acp", "goose", "cline", "kiro",
                     "junie", "qwen-code", "mistral-vibe", "grok-build", "devin", "auggie", "not-in-any-set"]
        let providers = ["anthropic", "openai", "openrouter", "google", "groq", "deepseek", "ollama", "together", "my-proxy"]
        await Snapshot.record("\(p)-brain-logos", size: CGSize(width: 620, height: 250), settle: 0.5) {
            VStack(alignment: .leading, spacing: 14) {
                HStack(spacing: 8) { ForEach(names, id: \.self) { BrainSourceIcon(brain: .acp($0), size: 28) } }
                HStack(spacing: 8) { ForEach(names, id: \.self) { BrainSourceIcon(brain: .acp($0), size: 16) } }
                HStack(spacing: 8) { ForEach(providers, id: \.self) { BrainSourceIcon(brain: .api($0), size: 28) } }
                HStack(spacing: 8) {
                    ForEach(["GitHub", "Notion", "Linear", "Executor", "Kernel", "Playwright browser", "Email (Resend)", "Brave Search",
                             "Email (any IMAP mailbox)", "Files on the server", "Fetch web pages", "Stripe", "Supabase", "My thing"], id: \.self) {
                        ConnectionIcon(name: $0, size: 32)
                    }
                }
            }
            .padding(20)
            .environment(app).environment(app.store!)
        }
    }

    @Test func onboarding() async {
        let blank = AppModel(credentials: InMemoryCredentialStore([]), transport: FixtureTransport(fresh: true))
        await Snapshot.record("\(p)-onboarding-1-welcome", size: Stage.sheet, settle: 2.5) { onboardingRoot(blank) }

        blank.onboarding.step = .connect
        blank.onboarding.serverText = "home-server:7777"
        blank.onboarding.code = "4829"
        await Snapshot.record("\(p)-onboarding-2-connect", size: Stage.sheet, schemes: .light, settle: 0.8) { onboardingRoot(blank) }
        blank.onboarding.code = "000000"
        blank.onboarding.error = AcornError(code: "invalid_code", message: "That pairing code isn't valid.",
                                            hint: "Codes expire after 10 minutes. Run `acorn pair` on the server for a new one.")
        await Snapshot.record("\(p)-onboarding-2-connect-error", size: Stage.sheet, settle: 0.8) { onboardingRoot(blank) }

        let fresh = await Stage.app(fresh: true)
        _ = Stage.onboarding(.brain, app: fresh)
        await Snapshot.record("\(p)-onboarding-3-brain", size: Stage.sheet, settle: 1.0) { onboardingRoot(fresh) }
        fresh.onboarding.step = .bot
        await Snapshot.record("\(p)-onboarding-4-bot", size: Stage.sheet, settle: 1.0) { onboardingRoot(fresh) }
        fresh.onboarding.step = .done
        fresh.onboarding.createdBot = Fixtures.bot("pip")
        await Snapshot.record("\(p)-onboarding-5-done", size: Stage.sheet, settle: 2.0) { onboardingRoot(fresh) }
    }

    #if os(macOS)
    @Test func commandPalette() async {
        let app = await Stage.app()
        app.open(bot: "bot_pip")
        app.showsCommandPalette = true
        await Snapshot.record("\(p)-command-palette", size: Stage.main, settle: 1.2) { root(app) }
    }

    @Test func panes() async {
        let app = await Stage.app()
        app.open(bot: "bot_pip")
        await Snapshot.record("\(p)-pane-sidebar", size: CGSize(width: 260, height: 820), settle: 1.0) {
            Sidebar().environment(app).environment(app.store!)
        }
        await Snapshot.record("\(p)-pane-inspector", size: CGSize(width: 320, height: 820), settle: 1.0) {
            BotInspector(bot: app.store!.bot("pip")!).environment(app).environment(app.store!)
        }
    }

    @Test func menuBar() async {
        let app = await Stage.app()
        await Snapshot.record("\(p)-menubar", size: CGSize(width: 360, height: 520), settle: 0.8) {
            MenuBarContent().environment(app).environment(app.store!)
        }
    }
    #endif

    // MARK: -

    @ViewBuilder
    func root(_ app: AppModel) -> some View {
        AcornRootView().environment(app).acornFlatChrome()
    }

    @ViewBuilder
    func onboardingRoot(_ app: AppModel) -> some View {
        OnboardingView().environment(app)
    }
}
