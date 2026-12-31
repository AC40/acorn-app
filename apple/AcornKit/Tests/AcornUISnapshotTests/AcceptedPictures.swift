#if os(macOS)
import AcornFixtures
import AcornKit
import AppKit
import SwiftUI
import Testing
@testable import AcornUI

@MainActor
@Suite("Accepted pictures", .serialized)
struct AcceptedPictures {
    static let folder = URL(fileURLWithPath: #filePath).deletingLastPathComponent().appendingPathComponent("Accepted")
    static let mostBytes = 3_300_000

    struct Look: Hashable {
        var theme: AcornTheme
        var dark: Bool
        var name: String { "\(theme.rawValue)-\(dark ? "dark" : "light")" }
        static let acorn = Look(theme: .acorn, dark: false), acornDark = Look(theme: .acorn, dark: true)
        static let quiet = Look(theme: .quiet, dark: false), quietDark = Look(theme: .quiet, dark: true)
        static let glass = Look(theme: .glass, dark: false), glassDark = Look(theme: .glass, dark: true)
        static let all = [acorn, acornDark, quiet, quietDark, glass, glassDark]
    }

    struct Shot {
        var name: String
        var size: CGSize
        var looks: [Look]
        var view: @MainActor () async -> AnyView

        init(_ name: String, _ width: CGFloat, _ height: CGFloat, _ looks: [Look], _ view: @escaping @MainActor () async -> some View) {
            self.name = name
            size = CGSize(width: width, height: height)
            self.looks = looks
            self.view = { AnyView(await view()) }
        }
    }

    private static func page(fresh: Bool = false, after change: (AppModel) -> Void, @ViewBuilder _ view: (AppModel) -> some View) async -> some View {
        let app = await Steady.app(fresh: fresh)
        app.showsInspector = false
        change(app)
        return view(app).environment(app).environment(app.store!)
    }

    private static func page(@ViewBuilder _ view: (AppModel) -> some View) async -> some View {
        await page(after: { _ in }, view)
    }

    private static func window(_ change: (AppModel) -> Void) async -> some View {
        await page(after: change) { _ in FlatRoot() }
    }

    static func section(_ name: String, _ section: SettingsSection, _ looks: [Look], height: CGFloat = 620) -> Shot {
        Shot("settings-\(name)", 640, height, looks) { await page { _ in NavigationStack { SettingsSectionView(section) }.background(AcornColor.canvas) } }
    }

    static func bot(_ section: BotSettingsSection) -> Shot {
        Shot("bot-\(section.rawValue)", 860, 600, section == .access ? [.acorn, .glass] : []) { await page { _ in BotSettingsView(botId: "bot_pip", section: section) } }
    }

    private static func step(_ name: String, _ step: OnboardingModel.Step, _ looks: [Look], _ change: @escaping (AppModel) -> Void = { _ in }) -> Shot {
        Shot("setup-\(name)", 760, 600, looks) {
            await page(fresh: true, after: { app in
                app.isOnboarding = true
                app.onboarding.step = step
                change(app)
            }) { _ in OnboardingView() }
        }
    }

    private static func waitingTasks(in store: AcornStore) {
        for (id, state, title, more) in [("t1", "queued", "Build Campus Clerk's own VPN", ""),
                                         ("t2", "failed", "Compare three hotels in Lisbon for the week of the board meeting", #","startedAt":"2024-12-17T09:40:00Z","finishedAt":"2024-12-17T09:52:11Z","error":"The brain did not answer""#)] {
            let task = #"{"id":"\#(id)","batchId":"x1","botId":"bot_pip","workerId":"bot_pip","threadId":"th_\#(id)","cardItemId":"","kind":"agent","title":"\#(title)","prompt":"Do it","startedBy":"bot","report":"all","state":"\#(state)","createdAt":"2024-12-17T09:40:00Z","updatedAt":"2024-12-17T09:40:00Z","steps":2\#(more)}"#
            guard let event = try? AcornJSON.decoder.decode(EventEnvelope.self, from: Data(#"{"type":"task.updated","seq":1,"data":\#(task)}"#.utf8)).event else { continue }
            store.apply(event)
        }
    }

    static let shots = parts + chats + library + settings + setup

    private static let parts: [Shot] = [
        Shot("parts", 620, 640, Look.all) { PartsPicture() },
        Shot("parts-list", 620, 560, Look.all) { await page { PartsListPicture(store: $0.store!) } },
        Shot("call-row", 260, 170, [.glassDark]) {
            await page { app in
                VStack(spacing: 8) {
                    ForEach(0..<3) { state in
                        LiveCallRow(bot: app.store!.bot("pip")!, isMuted: state == 1, hasStopped: state == 2, show: {}, toggleMute: {}, hangUp: {})
                    }
                }
                .padding(10)
            }
        },
        Shot("answer", 620, 660, [.acorn, .quietDark, .glass]) {
            MarkdownView(CalmAnswerTests.answer).padding(20).frame(maxHeight: .infinity, alignment: .top)
        },
    ]

    private static let chats: [Shot] = [
        Shot("chat", 960, 680, [.acorn, .glassDark]) { await window { $0.open(bot: "bot_pip") } },
        Shot("chat-work", 720, 680, [.acornDark, .glass]) { await window { $0.open(bot: "bot_scout") } },
        Shot("chat-error", 720, 680, [.quietDark]) { await window { $0.open(bot: "bot_fern") } },
        Shot("sidebar", 260, 680, [.acorn, .quietDark, .glass]) { await page(after: { $0.open(bot: "bot_pip") }) { _ in Sidebar() } },
        Shot("details", 320, 680, [.acorn, .quietDark]) { await page(after: { waitingTasks(in: $0.store!) }) { BotInspector(bot: $0.store!.bot("pip")!) } },
        Shot("details-heads", 320, 220, [.acorn, .quietDark]) {
            await page(after: { waitingTasks(in: $0.store!) }) { app in
                VStack(spacing: 0) {
                    ForEach(app.store!.tasks) { TaskPaneHead(task: $0) {} }
                    SidePaneHead(side: app.store!.side(of: "bot_pip")) {}
                }
                .frame(maxHeight: .infinity, alignment: .top)
                .environment(\.standsInSidePane, true)
            }
        },
        Shot("inbox", 720, 680, [.quiet, .glassDark]) { await page { _ in InboxView() } },
        Shot("events", 640, 760, [.acorn, .quietDark, .glassDark]) { await page { _ in EventsPicture() } },
        Shot("approvals", 560, 700, [.acorn, .acornDark, .glass]) {
            await page { app in
                ScrollView { VStack(alignment: .leading, spacing: 14) { ApprovalList(approvals: app.store!.pendingApprovals, showsBot: true) }.padding(16) }
            }
        },
    ]

    private static let library: [Shot] = [
        Shot("files", 720, 600, [.acorn, .glassDark]) { await page { _ in FilesView() } },
        Shot("files-narrow", 400, 600, [.quiet]) { await page { _ in FilesView() } },
        Shot("routines", 720, 600, [.acorn, .quietDark]) { await page { _ in ScrollView { RoutinesView().padding(20) }.background(AcornColor.canvas) } },
        Shot("routine", 560, 680, [.glass]) { await page { _ in RoutineDetail(routineId: "rtn_health") } },
        Shot("routine-editor", 560, 680, [.acornDark]) { await page { RoutineEditor(routine: $0.store!.routines.first { $0.id == "rtn_health" }, botId: "bot_fern") } },
        Shot("brains", 480, 520, [.quiet]) { await page { BrainPicker(current: $0.store!.bot("pip")!.brain) { _ in } } },
        Shot("commands", 720, 520, [.glassDark]) { await window { $0.open(bot: "bot_scout"); $0.showsCommandPalette = true } },
    ]

    private static let settings: [Shot] = [
        section("general", .general, [.acornDark]),
        section("server", .server, [.acorn]),
        section("features", .features, [.acorn, .glassDark]),
        section("access", .access, [.quiet]),
        section("connections", .connections, [.glass]),
        section("rules", .rules, [.acornDark]),
        section("agents", .agents, [.quietDark]),
        section("appearance", .appearance, [.quiet]),
        bot(.access),
    ]

    private static let setup: [Shot] = [
        step("welcome", .welcome, [.acorn]),
        step("connect-error", .connect, [.acornDark]) { app in
            app.onboarding.serverText = "home-server:7777"
            app.onboarding.code = "000000"
            app.onboarding.error = AcornError(code: "invalid_code", message: "That pairing code isn't valid.", hint: "Codes expire after 10 minutes. Run `acorn pair` on the server for a new one.")
        },
        step("brain", .brain, [.quiet]),
        step("bot", .bot, [.acorn]),
    ]

    @Test func namesAreGivenOnce() {
        #expect(Set(Self.shots.map(\.name)).count == Self.shots.count)
        let count = Self.shots.reduce(0) { $0 + $1.looks.count }
        #expect((40...60).contains(count), "\(count) pictures")
    }

    @Test(.alone) func theAppLooksAsAccepted() async throws {
        let accepts = ProcessInfo.processInfo.environment["ACORN_PICTURES"] == "accept", files = FileManager.default
        defer { Steady.leave() }
        Steady.settle(theme: .acorn)
        let note = Self.folder.appendingPathComponent("machine.txt")
        let machine = Steady.machine, accepted = (try? String(contentsOf: note, encoding: .utf8)) ?? ""
        if !accepts, accepted != machine {
            print("""
            Pictures: not compared, because text and controls look different here.
            Accepted on:
            \(accepted.isEmpty ? "(nothing yet)\n" : accepted)This Mac:
            \(machine)Look at the app, then run apple/Tools/pictures.sh accept
            """)
            return
        }
        let out = try Snapshot.output("differences")
        try? files.removeItem(at: out)
        if accepts { try files.createDirectory(at: Self.folder, withIntermediateDirectories: true) }

        var names: Set<String> = [], changed: [String] = []
        for theme in AcornTheme.allCases {
            for (name, picture) in try await draw(theme) {
                names.insert(name)
                let file = Self.folder.appendingPathComponent(name + ".png")
                let before = Picture(png: file)
                let diff = before.map { PictureDiff($0, picture) }
                if diff?.isSame == true { continue }
                changed.append(name)
                if let before, let diff, let sheet = diff.sheet(before, picture).png {
                    try files.createDirectory(at: out, withIntermediateDirectories: true)
                    try sheet.write(to: out.appendingPathComponent(name + ".png"))
                }
                if accepts {
                    try #require(picture.png).write(to: file)
                } else if let diff {
                    Issue.record("\(name): \(diff.words). See \(out.path)/\(name).png")
                } else {
                    Issue.record("\(name): there is no accepted picture. Run apple/Tools/pictures.sh accept")
                }
            }
        }

        let kept = ((try? files.contentsOfDirectory(at: Self.folder, includingPropertiesForKeys: [.fileSizeKey])) ?? []).filter { $0.pathExtension == "png" }
        for file in kept where !names.contains(file.deletingPathExtension().lastPathComponent) {
            if accepts { try files.removeItem(at: file) } else { Issue.record("\(file.lastPathComponent) belongs to no screen any more. Run apple/Tools/pictures.sh accept") }
        }
        if accepts { try machine.write(to: note, atomically: true, encoding: .utf8) }
        let bytes = kept.reduce(0) { $0 + ((try? $1.resourceValues(forKeys: [.fileSizeKey]).fileSize) ?? 0) }
        #expect(bytes < Self.mostBytes, "The accepted pictures take \(bytes) bytes")
        print("Pictures: \(names.count) drawn, \(changed.count) \(accepts ? "accepted anew" : "differ")\(changed.isEmpty ? "" : ": " + changed.sorted().joined(separator: ", "))")
    }

    private final class Drawing {
        let name: String
        let window: Steady.Window
        var last: Picture?
        var heights: [CGFloat] = []
        var isDone = false

        init(name: String, window: Steady.Window) {
            self.name = name
            self.window = window
        }
    }

    private func draw(_ theme: AcornTheme) async throws -> [(String, Picture)] {
        Steady.settle(theme: theme)
        var waiting: [Drawing] = []
        for shot in Self.shots {
            for look in shot.looks where look.theme == theme {
                waiting.append(Drawing(name: "\(shot.name)-\(look.name)", window: Steady.window(await shot.view(), size: shot.size, dark: look.dark)))
            }
        }
        var done: [(String, Picture)] = []
        await Snapshot.spin(0.6)
        for _ in 0..<12 where !waiting.isEmpty {
            await Snapshot.spin(0.3)
            try await Steady.rest()
            for w in waiting {
                let now = try #require(Steady.picture(of: w.window), "\(w.name) cannot be drawn")
                let heights = w.window.contentView.map(Steady.fields)?.map(\.frame.height) ?? []
                if w.last != nil, heights != w.heights { print("Pictures: \(w.name): its fields were \(w.heights) high, and are \(heights) after they were measured again") }
                w.heights = heights
                if now == w.last {
                    done.append((w.name, now.coarser))
                    w.isDone = true
                    w.window.contentView = nil
                    continue
                }
                w.last = now
                Steady.measureFieldsAgain(in: w.window)
            }
            waiting.removeAll(where: \.isDone)
        }
        for w in waiting { Issue.record("\(w.name) never comes to rest: something in it moves or shows the time") }
        return done
    }
}

private struct PartsPicture: View {
    @State private var text = "invoice"
    @State private var choice = "Week"

    var body: some View {
        VStack(alignment: .leading, spacing: 16) {
            PageHeader("Shared parts", "Each part once, on the page and on a card.") { Button("Add") {}.buttonStyle(.acornPrimary(small: true)) }
            HStack(spacing: 10) {
                Button("Save") {}.buttonStyle(.acornPrimary)
                Button("Cancel") {}.buttonStyle(.acornSecondary)
                Button("Delete") {}.buttonStyle(.acornPrimary(small: true, danger: true))
                Button("Not Now") {}.buttonStyle(.acornSecondary(small: true)).disabled(true)
                Button("Show All") {}.buttonStyle(.acornLink)
                Button {} label: { Image(systemName: "paperclip") }.buttonStyle(.acornIcon()).accessibilityLabel("Attach")
            }
            HStack(spacing: 8) {
                Chip("Balanced", icon: "slider.horizontal.3")
                Chip("Chosen", isOn: true)
                KeyCap("⌘K")
                Tag("Now", tint: AcornColor.moss)
                CountBadge(3)
                CountBadge(2, .waiting)
                CountBadge(8, .quiet)
                RiskBadge(.low)
                RiskBadge(.medium)
                RiskBadge(.high)
            }
            HStack(spacing: 8) {
                ForEach(Array([AcornColor.accent, AcornColor.moss, AcornColor.amber, AcornColor.rust, AcornColor.sky, AcornColor.plum].enumerated()), id: \.offset) { _, tint in
                    SymbolTile("folder.fill", tint: tint)
                    IconTile(symbol: "bell.fill", tint: tint)
                }
            }
            HStack(alignment: .top, spacing: 12) {
                VStack(alignment: .leading, spacing: 6) {
                    Text("On a card").font(.acornHeadline).foregroundStyle(AcornColor.ink)
                    Text("Second line").font(.acornBody).foregroundStyle(AcornColor.inkSecondary)
                    Text("Third line").font(.acornCaption).foregroundStyle(AcornColor.inkTertiary)
                }
                .frame(maxWidth: .infinity, alignment: .leading).acornCard()
                Text("let x = 42").font(.acornMono).foregroundStyle(AcornColor.ink).padding(12)
                    .frame(maxWidth: .infinity, alignment: .leading).acornSurface(AcornColor.sunken, radius: Radius.m)
                Text("Floats").font(.acornBody).foregroundStyle(AcornColor.ink).padding(12)
                    .frame(maxWidth: .infinity, alignment: .leading).acornFloating()
                Text("Outline").font(.acornBody).foregroundStyle(AcornColor.ink).padding(12)
                    .frame(maxWidth: .infinity, alignment: .leading).acornOutline(stroke: AcornColor.accent, lineWidth: 1.5)
            }
            SearchField("Search", text: $text)
            SegmentedChoice("Range", selection: $choice, options: ["Today", "Week", "Month"]) { $0 }
            ErrorMessageView(AcornError(code: "x", message: "The server does not answer.", hint: "Is it on? Run `acorn status` there."), retry: {})
            ActionBar {
                Button {} label: { Image(systemName: "doc.on.doc") }.buttonStyle(.acornIcon(size: 24)).accessibilityLabel("Copy")
                ActionBarDivider()
                Button {} label: { Label("Reply", systemImage: "arrowshape.turn.up.left") }.buttonStyle(.acornBar)
            }
        }
        .padding(20)
        .frame(maxHeight: .infinity, alignment: .top)
    }
}

private struct PartsListPicture: View {
    var store: AcornStore
    @State private var on = true
    @State private var off = false
    @State private var model = "Fast"

    var body: some View {
        VStack(alignment: .leading, spacing: 18) {
            SettingsGroup("Group", footer: "One line below the group says what it does.") {
                SettingsRow(icon: "bell.fill", iconTint: AcornColor.moss, title: "A switch that is on", subtitle: "What it does, in a few words.") {
                    Toggle("A switch that is on", isOn: $on).labelsHidden().toggleStyle(.switch).tint(AcornColor.moss)
                }
                RowDivider()
                SettingsRow(title: "A switch that is off") { Toggle("A switch that is off", isOn: $off).labelsHidden().toggleStyle(.switch).tint(AcornColor.moss) }
                RowDivider()
                SettingsRow(title: "A choice") { PopUpPicker("A choice", selection: $model) { ForEach(["Fast", "Careful"], id: \.self) { Text($0).tag($0) } }.labelsHidden().fixedSize() }
                RowDivider()
                Button {} label: { SettingsRow(icon: "folder.fill", iconTint: AcornColor.sky, title: "A row that opens a page") { RowChevron() } }.buttonStyle(.acornRow)
                RowDivider()
                AddRow("Add a Row") {}
            }
            HStack(spacing: 14) {
                ForEach(store.bots.prefix(5)) { BotAvatar(bot: $0, size: 40, showsStatus: true) }
                BotFaces(bots: Array(store.bots.prefix(3)))
            }
            SkeletonRows(count: 2)
        }
        .padding(20)
        .frame(maxHeight: .infinity, alignment: .top)
    }
}

private struct EventsPicture: View {
    private static func event(_ id: String, _ minute: Int, _ kind: ItemKind, _ text: String, _ data: JSONValue, by author: Author = Author(type: .user)) -> ThreadEvent {
        ThreadEvent(Item(id: id, threadId: "thr_pip", seq: minute, kind: kind, author: author,
                         createdAt: Date(timeIntervalSince1970: 1_798_273_800 + Double(minute) * 60), status: .done, text: text, data: data))!
    }
    private static func mail(_ id: String, _ minute: Int, _ from: String, _ subject: String) -> ThreadEvent {
        event(id, minute, .userMessage, "Hi,\n\nthe table is free at 19:30. Shall I keep it?\n\n\(from)",
              .object(["source": .object(["kind": "email", "from": .string(from), "subject": .string(subject), "to": "pip@example.com"])]))
    }
    private static func run(_ id: String, _ minute: Int, _ name: String) -> ThreadEvent {
        event(id, minute, .routineRun, "Check my calendar and tell me what matters today.", .object(["routineId": "r", "routineName": .string(name)]))
    }
    private static let note = event("b1", 9, .botMessage, "Trattoria Lume has **4.7** stars and a free table at 19:30.",
                                    .object(["fromBotId": "bot_scout", "toBotId": "bot_pip", "direction": "in"]), by: Author(type: .bot, id: "bot_scout", name: "Scout"))
    private static let mails = [mail("m1", 1, "Lena Hoffmann", "Dinner on Friday"), mail("m2", 2, "Trattoria Lume", "Your table"), mail("m3", 3, "Jonas", "Re: Slides")]

    private func row(_ events: [ThreadEvent], open: [String] = []) -> some View {
        let focus = ThreadFocus()
        open.forEach(focus.unfold)
        return Row(events: events, focus: focus)
    }
    private struct Row: View {
        var events: [ThreadEvent]
        var focus: ThreadFocus
        @Environment(AcornStore.self) private var store
        var body: some View { if let bot = store.bot("pip") { EventsRow(events: events, bot: bot).environment(focus) } }
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 14) {
            row([Self.run("r0", 0, "Morning briefing")])
            row([Self.note])
            row(Self.mails)
            row([Self.run("r1", 4, "Price watch"), Self.run("r2", 5, "Inbox check")])
            row([Self.mails[0], Self.run("r3", 6, "Price watch"), Self.note])
            row([Self.note], open: ["b1"])
            row(Self.mails, open: [EventsRow.groupKey(Self.mails), "m2"])
        }
        .padding(20)
        .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
        .background(AcornColor.canvas)
    }
}
#endif
