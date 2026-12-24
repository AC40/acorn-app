import AcornKit
import SwiftUI
import WidgetKit

/// The four widgets.
public enum WidgetKind: String, CaseIterable, Sendable {
    case approvals, unread, bot, routines

    /// The name the system knows the widget by. It must not change: the
    /// user's widgets would disappear.
    public var id: String { "app.acorn.widget." + rawValue }

    public var title: String {
        switch self {
        case .approvals: "Needs You"
        case .unread: "Unread Bots"
        case .bot: "Bot"
        case .routines: "Next Routines"
        }
    }

    public var note: String {
        switch self {
        case .approvals: "Requests and questions that wait for you."
        case .unread: "Bots with new messages."
        case .bot: "What one bot does now, and its last message."
        case .routines: "What your bots will do next."
        }
    }

    public var families: [WidgetFamily] {
        #if os(iOS)
        switch self {
        case .approvals, .routines: [.systemSmall, .systemMedium, .systemLarge, .accessoryCircular, .accessoryRectangular, .accessoryInline]
        case .unread: [.systemSmall, .systemMedium, .systemLarge, .accessoryCircular, .accessoryRectangular]
        case .bot: [.systemSmall, .systemMedium, .accessoryCircular, .accessoryRectangular]
        }
        #else
        self == .bot ? [.systemSmall, .systemMedium] : [.systemSmall, .systemMedium, .systemLarge]
        #endif
    }

    var symbol: String {
        switch self {
        case .approvals: "hand.raised.fill"
        case .unread: "bubble.left.fill"
        case .bot: "bubble.left.fill"
        case .routines: "clock.arrow.circlepath"
        }
    }

    /// Where a tap goes that hits no row.
    var link: DeepLink { self == .routines ? .routines : .inbox }
}

/// A widget's content in one size. The same view draws the real widget and
/// the pictures in the tests.
public struct AcornWidgetView: View {
    var kind: WidgetKind
    var family: WidgetFamily
    var result: GlanceResult
    /// The chosen bot of the bot widget.
    var chatId: String?
    var now: Date
    @Environment(\.widgetRenderingMode) private var mode

    public init(kind: WidgetKind, family: WidgetFamily, result: GlanceResult, chatId: String? = nil, now: Date = Date()) {
        self.kind = kind
        self.family = family
        self.result = result
        self.chatId = chatId
        self.now = now
    }

    private var isAccessory: Bool {
        #if os(iOS)
        [.accessoryCircular, .accessoryRectangular, .accessoryInline].contains(family)
        #else
        false
        #endif
    }

    public var body: some View {
        Group {
            if isAccessory { accessory } else { system }
        }
        .widgetURL(tap)
    }

    private var tap: URL {
        guard let g = result.glance else { return DeepLink.inbox.url }
        switch kind {
        case .approvals: return g.approvals.count == 1 ? g.approvals[0].link.url : kind.link.url
        case .unread: return g.unread.count == 1 ? g.unread[0].link.url : kind.link.url
        case .bot: return chat(g)?.link.url ?? kind.link.url
        case .routines: return family == .systemSmall || isAccessory ? (g.upcoming(at: now).first?.link.url ?? kind.link.url) : kind.link.url
        }
    }

    private func chat(_ g: Glance) -> GlanceChat? { chatId.map { g.chat($0) } ?? g.chats.first { !$0.isGroup } ?? g.chats.first }

    // MARK: Home Screen and desktop

    @ViewBuilder private var system: some View {
        switch result {
        case .ready(let g, let live):
            VStack(alignment: .leading, spacing: 0) {
                switch kind {
                case .approvals: approvals(g)
                case .unread: unread(g)
                case .bot: bot(g)
                case .routines: routines(g)
                }
                if !live { asOf(g.date) }
            }
            .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
        case .signedOut: notice("Not connected", "Open Acorn to connect it to your server.", symbol: "server.rack")
        case .refused: notice("Signed out", "The server no longer knows this device. Open Acorn to pair it again.", symbol: "person.crop.circle.badge.xmark")
        case .hidden: notice("Acorn is locked", "Open Acorn to see your bots.", symbol: "lock.fill")
        case .unreachable: notice("No connection", "The server can't be reached.", symbol: "wifi.slash")
        }
    }

    private func notice(_ title: String, _ text: String, symbol: String) -> some View {
        VStack(alignment: .leading, spacing: 4) {
            Image(systemName: symbol).font(.system(size: 18, weight: .semibold)).foregroundStyle(AcornColor.accent).widgetAccentable()
            Spacer(minLength: 0)
            Text(title).font(.subheadline.weight(.semibold)).foregroundStyle(AcornColor.ink)
            Text(text).font(.caption).foregroundStyle(AcornColor.inkSecondary).minimumScaleFactor(0.85)
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
        .accessibilityElement(children: .combine)
    }

    private func asOf(_ date: Date) -> some View {
        Label("As of \(Self.when(date, now: now))", systemImage: "wifi.slash")
            .font(.caption2).foregroundStyle(AcornColor.inkTertiary).lineLimit(1).padding(.top, 4)
    }

    private func header(_ count: Int?) -> some View {
        HStack(spacing: 6) {
            Image(systemName: kind.symbol).font(.caption.weight(.semibold)).foregroundStyle(AcornColor.accent).widgetAccentable()
            Text(kind.title).font(.caption.weight(.semibold)).foregroundStyle(AcornColor.inkSecondary).lineLimit(1).minimumScaleFactor(0.8)
            Spacer(minLength: 2)
            if let count, count > 0, family != .systemSmall {
                Text("\(count)").font(.caption.weight(.semibold).monospacedDigit()).foregroundStyle(AcornColor.accent).widgetAccentable()
            }
        }
    }

    private func empty(_ title: String, _ text: String) -> some View {
        VStack(alignment: .leading, spacing: 2) {
            Spacer(minLength: 0)
            Text(title).font(.subheadline.weight(.semibold)).foregroundStyle(AcornColor.ink)
            Text(text).font(.caption).foregroundStyle(AcornColor.inkSecondary).minimumScaleFactor(0.85)
        }
        .accessibilityElement(children: .combine)
    }

    private func number(_ n: Int, _ label: String) -> some View {
        VStack(alignment: .leading, spacing: 0) {
            Text(n, format: .number).font(.system(size: 34, weight: .semibold, design: AcornTheme.current.displayDesign)).foregroundStyle(AcornColor.ink)
                .contentTransition(.numericText()).widgetAccentable()
            Text(label).font(.caption).foregroundStyle(AcornColor.inkSecondary).lineLimit(1)
        }
        .accessibilityElement(children: .combine)
    }

    private var rows: Int { family == .systemLarge ? 6 : 2 }

    /// Rows of one kind, with a line for what does not fit.
    private func list<T: Identifiable>(_ all: [T], @ViewBuilder row: @escaping (T) -> some View) -> some View {
        let shown = all.prefix(rows)
        return VStack(alignment: .leading, spacing: family == .systemLarge ? 11 : 8) {
            ForEach(shown) { row($0) }
            if all.count > shown.count, family == .systemLarge {
                Text("\(all.count - shown.count) more").font(.caption).foregroundStyle(AcornColor.inkTertiary)
            }
        }
        .padding(.top, 9)
    }

    private func row(_ link: DeepLink, avatar: Avatar?, title: String, text: String, trailing: String? = nil, tint: Color = AcornColor.inkTertiary, lines: Int = 1) -> some View {
        Link(destination: link.url) {
            HStack(alignment: .center, spacing: 10) {
                WidgetBlob(avatar: avatar, size: 28)
                VStack(alignment: .leading, spacing: 1) {
                    HStack(alignment: .firstTextBaseline, spacing: 6) {
                        Text(title).font(.footnote.weight(.semibold)).foregroundStyle(AcornColor.ink).lineLimit(1)
                        Spacer(minLength: 0)
                        if let trailing {
                            Text(trailing).font(.caption2.weight(.medium).monospacedDigit()).foregroundStyle(tint).lineLimit(1).layoutPriority(1)
                        }
                    }
                    if !text.isEmpty {
                        Text(text).font(.caption).foregroundStyle(AcornColor.inkSecondary).lineLimit(lines).privacySensitive()
                    }
                }
            }
        }
        .accessibilityElement(children: .combine)
    }

    // MARK: Approvals

    @ViewBuilder private func approvals(_ g: Glance) -> some View {
        // A card that ran out waits for nobody.
        let open = g.approvals.filter { ($0.expiresAt ?? .distantFuture) > now }
        header(open.count)
        if open.isEmpty { empty("All clear", "Nothing waits for you.") } else if family == .systemSmall {
            Spacer(minLength: 4)
            HStack(alignment: .bottom) {
                number(open.count, open.count == 1 ? "request" : "requests")
                Spacer(minLength: 0)
                WidgetBlob(avatar: open[0].avatar, size: 34)
            }
            Text(Self.sentence(open[0])).font(.caption).foregroundStyle(AcornColor.inkSecondary).lineLimit(2).privacySensitive().padding(.top, 4)
        } else {
            list(open) { a in
                row(a.link, avatar: a.avatar, title: a.botName, text: a.line, trailing: Self.age(a.createdAt, now: now),
                    tint: a.isSerious ? AcornColor.rust : AcornColor.inkTertiary)
            }
            Spacer(minLength: 0)
        }
    }

    static func sentence(_ a: GlanceApproval) -> String { a.isQuestion ? "\(a.botName) asks: \(a.text)" : "\(a.botName) wants to \(a.text)" }

    // MARK: Unread

    @ViewBuilder private func unread(_ g: Glance) -> some View {
        header(g.unread.count)
        if g.chats.isEmpty { empty("No bots yet", "Make one in Acorn.") } else if g.unread.isEmpty { empty("All read", "No new messages.") } else if family == .systemSmall {
            Spacer(minLength: 4)
            number(g.unreadCount, g.unreadCount == 1 ? "new message" : "new messages")
            HStack(spacing: -6) { ForEach(g.unread.prefix(4)) { WidgetBlob(avatar: $0.avatars.first, size: 28) } }.padding(.top, 6)
                .accessibilityLabel("From " + g.unread.prefix(4).map(\.name).formatted(.list(type: .and)))
        } else {
            list(g.unread) { c in
                row(c.link, avatar: c.avatars.first, title: c.name, text: c.preview ?? "New message", trailing: c.unread > 99 ? "99+" : "\(c.unread)", tint: AcornColor.accent)
            }
            Spacer(minLength: 0)
        }
    }

    // MARK: One bot

    @ViewBuilder private func bot(_ g: Glance) -> some View {
        if let c = chat(g) {
            let status = Self.status(c)
            if family == .systemSmall {
                HStack(alignment: .top) {
                    WidgetBlob(avatar: c.avatars.first, size: 46, state: c.state)
                    Spacer()
                    if c.unread > 0 { count(c.unread) }
                }
                Spacer(minLength: 4)
                Text(c.name).font(.subheadline.weight(.semibold)).foregroundStyle(AcornColor.ink).lineLimit(1)
                Text(status.text).font(.caption).foregroundStyle(status.tint).lineLimit(2).privacySensitive()
            } else {
                HStack(alignment: .top, spacing: 14) {
                    WidgetBlob(avatar: c.avatars.first, size: 58, state: c.state)
                    VStack(alignment: .leading, spacing: 2) {
                        HStack(spacing: 6) {
                            Text(c.name).font(.headline).foregroundStyle(AcornColor.ink).lineLimit(1)
                            Spacer(minLength: 0)
                            if c.unread > 0 { count(c.unread) }
                        }
                        Text(status.text).font(.caption).foregroundStyle(status.tint).lineLimit(1).privacySensitive()
                        if let p = c.preview {
                            Text(p).font(.footnote).foregroundStyle(AcornColor.inkSecondary).lineLimit(3).privacySensitive().padding(.top, 4)
                        }
                    }
                }
                Spacer(minLength: 0)
            }
        } else if g.chats.isEmpty { header(nil); empty("No bots yet", "Make one in Acorn.") } else {
            header(nil)
            empty("Bot not found", "It may be deleted. Edit the widget to choose another.")
        }
    }

    private func count(_ n: Int) -> some View {
        Text(n > 99 ? "99+" : "\(n)").font(.caption.weight(.semibold).monospacedDigit()).foregroundStyle(AcornColor.onAccent)
            .padding(.horizontal, 6).padding(.vertical, 1).background(AcornColor.accent, in: Capsule()).widgetAccentable()
            .accessibilityLabel("\(n) unread")
    }

    static func status(_ c: GlanceChat) -> (text: String, tint: Color) {
        switch c.state {
        case .waiting: ("Needs you", AcornColor.amber)
        case .working: (c.detail.flatMap { $0.isEmpty ? nil : $0 } ?? "Working…", AcornColor.accent)
        case .offline: ("Offline", AcornColor.inkTertiary)
        case .error: ("Has a problem", AcornColor.rust)
        case .idle: (c.unread > 0 ? (c.unread == 1 ? "1 new message" : "\(c.unread) new messages") : "Ready", AcornColor.inkSecondary)
        }
    }

    // MARK: Routines

    @ViewBuilder private func routines(_ g: Glance) -> some View {
        let next = g.upcoming(at: now)
        header(nil)
        if next.isEmpty { empty(g.routines.isEmpty ? "No routines" : "Nothing planned", g.routines.isEmpty ? "Ask a bot to do something every day." : "No routine will run by itself.") } else if family == .systemSmall {
            Spacer(minLength: 4)
            WidgetBlob(avatar: next[0].avatar, size: 30)
            Text(next[0].isRunning ? "Runs now" : Self.when(next[0].nextRunAt ?? now, now: now)).font(.title3.weight(.semibold)).foregroundStyle(AcornColor.ink)
                .lineLimit(1).minimumScaleFactor(0.7).padding(.top, 4).widgetAccentable()
            Text(next[0].name).font(.caption).foregroundStyle(AcornColor.inkSecondary).lineLimit(2).privacySensitive()
        } else {
            list(next) { r in
                row(r.link, avatar: r.avatar, title: r.name, text: r.botName, trailing: r.isRunning ? "Runs now" : Self.when(r.nextRunAt ?? now, now: now),
                    tint: r.isRunning ? AcornColor.accent : AcornColor.inkSecondary)
            }
            Spacer(minLength: 0)
        }
    }

    // MARK: Lock Screen

    @ViewBuilder private var accessory: some View {
        #if os(iOS)
        let line = accessoryLine
        switch family {
        case .accessoryInline: Label(line.title, systemImage: line.symbol)
        case .accessoryCircular:
            ZStack {
                AccessoryWidgetBackground()
                if let n = line.count, n > 0 {
                    VStack(spacing: 0) {
                        Image(systemName: line.symbol).font(.caption2.weight(.semibold))
                        Text(n > 99 ? "99+" : "\(n)").font(.title3.weight(.semibold).monospacedDigit()).minimumScaleFactor(0.7).widgetAccentable()
                    }
                } else if let short = line.short {
                    VStack(spacing: 0) {
                        Image(systemName: line.symbol).font(.caption2.weight(.semibold))
                        Text(short).font(.caption.weight(.semibold).monospacedDigit()).lineLimit(1).minimumScaleFactor(0.6).padding(.horizontal, 3).widgetAccentable()
                    }
                } else if case .ready(let g, _) = result, kind == .bot, let c = chat(g) {
                    WidgetBlob(avatar: c.avatars.first, size: 40)
                } else { Image(systemName: line.symbol).font(.title3.weight(.semibold)).widgetAccentable() }
            }
            .accessibilityElement(children: .ignore)
            .accessibilityLabel(line.title + (line.text.isEmpty ? "" : ". " + line.text))
        default:
            VStack(alignment: .leading, spacing: 1) {
                Label(line.title, systemImage: line.symbol).font(.headline).lineLimit(1).minimumScaleFactor(0.75).widgetAccentable()
                Text(line.text).font(.caption).lineLimit(2).foregroundStyle(.secondary).privacySensitive()
            }
            .frame(maxWidth: .infinity, alignment: .leading)
            .accessibilityElement(children: .combine)
        }
        #endif
    }

    private struct Line { var title: String; var text = ""; var symbol: String; var count: Int?; var short: String? }

    private var accessoryLine: Line {
        switch result {
        case .signedOut: return Line(title: "Not connected", text: "Open Acorn to connect it.", symbol: "server.rack")
        case .refused: return Line(title: "Signed out", text: "Open Acorn to pair it again.", symbol: "person.crop.circle.badge.xmark")
        case .hidden: return Line(title: "Acorn is locked", text: "Open Acorn to see your bots.", symbol: "lock.fill")
        case .unreachable: return Line(title: "No connection", text: "The server can't be reached.", symbol: "wifi.slash")
        case .ready(let g, let live):
            let old = live ? "" : "As of \(Self.when(g.date, now: now)). "
            switch kind {
            case .approvals:
                let open = g.approvals.filter { ($0.expiresAt ?? .distantFuture) > now }
                guard let first = open.first else { return Line(title: "All clear", text: old + "Nothing waits for you.", symbol: "checkmark") }
                return Line(title: open.count == 1 ? "1 request" : "\(open.count) requests", text: old + Self.sentence(first), symbol: kind.symbol, count: open.count)
            case .unread:
                guard let first = g.unread.first else { return Line(title: "All read", text: old + "No new messages.", symbol: "checkmark") }
                return Line(title: g.unreadCount == 1 ? "1 new message" : "\(g.unreadCount) new messages", text: old + first.name + (first.preview.map { ": " + $0 } ?? ""), symbol: kind.symbol, count: g.unreadCount)
            case .bot:
                guard let c = chat(g) else { return Line(title: "Bot not found", text: "Edit the widget.", symbol: "questionmark") }
                return Line(title: c.name, text: old + Self.status(c).text, symbol: c.state == .waiting ? "hand.raised.fill" : kind.symbol, count: c.unread > 0 ? c.unread : nil)
            case .routines:
                guard let r = g.upcoming(at: now).first else { return Line(title: "Nothing planned", text: "No routine will run by itself.", symbol: "clock") }
                let time = r.isRunning ? "Runs now" : Self.when(r.nextRunAt ?? now, now: now)
                let short = r.isRunning ? "Now" : r.nextRunAt.map { $0.timeIntervalSince(now) < 86_400 ? $0.formatted(date: .omitted, time: .shortened) : $0.formatted(.dateTime.weekday(.abbreviated)) }
                return Line(title: time, text: r.name, symbol: kind.symbol, short: short)
            }
        }
    }

    // MARK: Words

    /// "18:00", "Tomorrow 9:00", "Fri 9:00", "12 Jan".
    static func when(_ date: Date, now: Date, calendar: Calendar = .current) -> String {
        let time = date.formatted(date: .omitted, time: .shortened)
        let days = calendar.dateComponents([.day], from: calendar.startOfDay(for: now), to: calendar.startOfDay(for: date)).day ?? 0
        switch days {
        case 0: return time
        case 1: return "Tomorrow \(time)"
        case -1: return "yesterday \(time)"
        case 2...6: return date.formatted(.dateTime.weekday(.abbreviated)) + " " + time
        default: return date.formatted(.dateTime.day().month(.abbreviated))
        }
    }

    static func age(_ date: Date, now: Date) -> String {
        let s = max(0, now.timeIntervalSince(date))
        return s < 60 ? "now" : s < 3600 ? "\(Int(s / 60)) min" : s < 86_400 ? "\(Int(s / 3600)) h" : "\(Int(s / 86_400)) d"
    }
}

/// Behind a widget: the theme's page, always solid.
public struct AcornWidgetBackground: View {
    public init() {}
    public var body: some View {
        ZStack {
            if AcornTheme.current.isTranslucent { Rectangle().fill(AcornTheme.quietPage) }
            AcornColor.canvas
        }
    }
}

/// A bot's face that stands still. In the tinted and the Lock Screen style
/// the system keeps only light and dark, so there it is a picture.
struct WidgetBlob: View {
    var avatar: Avatar?
    var size: CGFloat
    var state: GlanceChat.State = .idle
    @Environment(\.widgetRenderingMode) private var mode

    private var blob: some View {
        BlobView(avatar: avatar ?? Avatar(colors: AcornColor.blobPalettes[8], seed: 3), mood: state == .error ? .error : .idle, animated: false)
            .frame(width: size, height: size)
    }

    var body: some View {
        if mode == .fullColor { blob } else if let image = picture { image.resizable().widgetAccentedRenderingMode(.desaturated).frame(width: size, height: size).accessibilityHidden(true) }
    }

    private var picture: Image? {
        let r = ImageRenderer(content: blob)
        r.scale = 3
        #if os(macOS)
        return r.nsImage.map(Image.init(nsImage:))
        #else
        return r.uiImage.map(Image.init(uiImage:))
        #endif
    }
}
