import SwiftUI

/// The routines as a list or as a week.
struct RoutineLayoutChoice: View {
    @Binding var layout: RoutineLayout
    var body: some View { SegmentedChoice(String(localized: "View"), selection: $layout, options: RoutineLayout.allCases) { $0.title }.fixedSize() }
}

/// Seven days of routines: a grid of hours where there is room, else a list
/// of days. What was shows how it went, what comes shows when.
struct RoutineWeekView: View {
    var botId: String?
    var open: (String) -> Void
    @Environment(AcornStore.self) private var store
    @State private var week: RoutineWeek?
    @State private var error: AcornError?
    /// Weeks from this one.
    @State private var offset = 0
    @State private var width: CGFloat = 0

    /// Asks again when a routine changed or ran.
    private struct Key: Hashable {
        var offset: Int
        var routines: [String]
    }

    private func state(_ r: Routine) -> String {
        "\(r.id) \(r.enabled) \(r.running) \(r.nextRunAt?.timeIntervalSince1970 ?? 0) \(r.lastRunAt?.timeIntervalSince1970 ?? 0)"
    }

    private var routines: [Routine] { botId.map { store.routines(for: $0) } ?? store.routines }

    var body: some View {
        VStack(alignment: .leading, spacing: 12) {
            if let week {
                let plan = RoutineWeekPlan(week)
                pager(plan)
                if plan.days.allSatisfy(\.isEmpty) {
                    EmptyStateView(symbol: "calendar", title: String(localized: "Nothing in this week"), message: offset < 0 ? String(localized: "No routine ran in these days, or its runs are too long ago.") : String(localized: "No routine is due in these days."))
                        .frame(maxWidth: .infinity)
                } else if width >= 560 {
                    RoutineWeekGrid(plan: plan, width: width, open: open)
                } else {
                    RoutineWeekDays(plan: plan, open: open)
                }
                if let note = note(week) {
                    Text(note).font(.acornCaption).foregroundStyle(AcornColor.inkSecondary).fixedSize(horizontal: false, vertical: true)
                }
            } else if let error {
                ErrorMessageView(error) { Task { await load() } }
            } else {
                SkeletonRows(count: 6)
            }
        }
        // The grid is as wide as it was told: without a minimum of its own the
        // page can get narrower than that, and the grid is told again.
        .frame(minWidth: 0, maxWidth: .infinity, alignment: .leading)
        .onGeometryChange(for: CGFloat.self) { $0.size.width } action: { width = $0 }
        .task(id: Key(offset: offset, routines: routines.map(state))) { await load() }
    }

    private func pager(_ plan: RoutineWeekPlan) -> some View {
        HStack(spacing: 6) {
            Button { offset -= 1 } label: { Image(systemName: "chevron.left") }
                .buttonStyle(.acornIcon(size: 24)).disabled(offset <= -8).help("Week before").accessibilityLabel("Week before")
            if let a = plan.days.first?.date, let b = plan.days.last?.date {
                Text("\(plan.text(a, .dateTime.day().month())) to \(plan.text(b, .dateTime.day().month()))")
                    .font(.acornCallout.weight(.semibold)).foregroundStyle(AcornColor.ink).monospacedDigit()
                    .accessibilityAddTraits(.isHeader)
            }
            Button { offset += 1 } label: { Image(systemName: "chevron.right") }
                .buttonStyle(.acornIcon(size: 24)).disabled(offset >= 8).help("Next week").accessibilityLabel("Next week")
            if offset != 0 { Button("Today") { offset = 0 }.buttonStyle(.acornLink(.acornCallout)).padding(.leading, 4) }
            Spacer(minLength: 0)
        }
    }

    private func note(_ week: RoutineWeek) -> String? {
        var parts: [String] = []
        if week.zone.secondsFromGMT(for: week.from) != TimeZone.current.secondsFromGMT(for: week.from) { parts.append(String(localized: "Times are in \(week.timezone).")) }
        if routines.contains(where: { $0.enabled && $0.triggers.contains { $0.type != .schedule } }) {
            parts.append(String(localized: "Runs that wait for mail, a change or a webhook show once they ran."))
        }
        return parts.isEmpty ? nil : parts.joined(separator: " ")
    }

    private func load() async {
        do {
            var start: String?
            if offset != 0 {
                var c = Calendar(identifier: .gregorian)
                c.timeZone = week?.zone ?? .current
                let p = c.dateComponents([.year, .month, .day], from: c.date(byAdding: .day, value: offset * 7, to: Date()) ?? Date())
                start = String(format: "%04d-%02d-%02d", p.year ?? 0, p.month ?? 0, p.day ?? 0)
            }
            let w = try await store.api.routineWeek(bot: botId, start: start)
            guard !Task.isCancelled else { return }
            week = w
            error = nil
        } catch {
            guard !Task.isCancelled else { return }
            // What is there stays while the server is away.
            if week == nil { self.error = AcornError.from(error) } else { store.report(error) }
        }
    }
}

/// The state of a run, as a small symbol. Nothing for one that comes.
private struct RunMark: View {
    var status: RunStatus

    var body: some View {
        switch status {
        case .ok: Image(systemName: "checkmark.circle.fill").foregroundStyle(AcornColor.moss)
        case .error: Image(systemName: "exclamationmark.triangle.fill").foregroundStyle(AcornColor.rust)
        case .skipped: Image(systemName: "minus.circle").foregroundStyle(AcornColor.inkTertiary)
        case .running: Image(systemName: "circle.dotted").foregroundStyle(AcornColor.accent)
        }
    }
}

extension RunStatus {
    var weekWord: String {
        switch self {
        case .ok: String(localized: "Done")
        case .error: String(localized: "Failed")
        case .skipped: String(localized: "Skipped")
        case .running: String(localized: "Running")
        }
    }
}

extension AcornStore {
    /// The color of a routine is that of its bot.
    fileprivate func tint(routine id: String) -> Color {
        routines.first { $0.id == id }.flatMap { bot($0.botId)?.avatar.colors.first }.map { Color(hex: $0) } ?? AcornColor.sky
    }

    fileprivate func name(routine id: String) -> String { routines.first { $0.id == id }?.name ?? String(localized: "Routine") }
}

// MARK: - Grid

private struct RoutineWeekGrid: View {
    var plan: RoutineWeekPlan
    var width: CGFloat
    var open: (String) -> Void
    @Environment(AcornStore.self) private var store

    private static let hour: CGFloat = 36
    private static let side: CGFloat = 44
    private var column: CGFloat { max(40, (width - Self.side) / 7) }

    var body: some View {
        VStack(spacing: 0) {
            HStack(spacing: 0) {
                Color.clear.frame(width: Self.side, height: 1)
                ForEach(plan.days) { d in
                    let today = plan.calendar.isDateInToday(d.date)
                    VStack(spacing: 1) {
                        Text(plan.text(d.date, .dateTime.weekday(.abbreviated))).font(.acornMicro).foregroundStyle(today ? AcornColor.accent : AcornColor.inkSecondary)
                        Text(plan.text(d.date, .dateTime.day())).font(.acornCallout.weight(.semibold)).foregroundStyle(today ? AcornColor.accent : AcornColor.ink).monospacedDigit()
                    }
                    .frame(width: column)
                    .accessibilityElement(children: .ignore)
                    .accessibilityLabel(plan.text(d.date, .dateTime.weekday(.wide).day().month(.wide)))
                    .accessibilityAddTraits(.isHeader)
                }
            }
            .padding(.vertical, 8)
            ForEach(plan.often, id: \.self) { often($0) }
            if !plan.often.isEmpty { Color.clear.frame(height: 6) }
            RowDivider(inset: 0)
            hours
        }
        .acornSurface()
    }

    /// A routine that runs often: a bar over its days.
    private func often(_ id: String) -> some View {
        let tint = store.tint(routine: id)
        let bands = plan.days.map { d in d.bands.filter { $0.routineId == id } }
        let failed = bands.joined().reduce(0) { $0 + $1.failed }
        let every = bands.joined().first.map { RoutineWeekPlan.every($0.everySeconds) } ?? ""
        return Button { open(id) } label: {
            HStack(spacing: 0) {
                Color.clear.frame(width: Self.side)
                ForEach(Array(bands.enumerated()), id: \.offset) { _, b in
                    Rectangle().fill(b.isEmpty ? .clear : tint.opacity(0.18)).frame(width: column)
                }
            }
            .frame(height: 20)
            .overlay(alignment: .leading) {
                HStack(spacing: 5) {
                    if failed > 0 { RunMark(status: .error) }
                    Text(store.name(routine: id)).foregroundStyle(AcornColor.ink)
                    Text(every).foregroundStyle(AcornColor.inkSecondary)
                }
                .font(.acornMicro).lineLimit(1)
                .padding(.leading, Self.side + 6 + column * CGFloat(bands.firstIndex { !$0.isEmpty } ?? 0))
            }
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .padding(.bottom, 2)
        .help("\(store.name(routine: id)), \(every)")
        .accessibilityLabel("\(store.name(routine: id)), \(every)\(failed > 0 ? String(localized: ", \(failed) failed") : "")")
    }

    private var hours: some View {
        let count = plan.hours.count - 1
        return ZStack(alignment: .topLeading) {
            VStack(spacing: 0) {
                ForEach(0..<count, id: \.self) { i in
                    HStack(alignment: .top, spacing: 0) {
                        Text(label(plan.hours.lowerBound + i)).font(.acornMicro).foregroundStyle(AcornColor.inkTertiary).monospacedDigit().lineLimit(1)
                            .frame(width: Self.side - 6, alignment: .trailing).padding(.trailing, 6)
                            .offset(y: i == 0 ? 2 : -6)
                        Spacer(minLength: 0)
                    }
                    .frame(height: Self.hour, alignment: .top)
                    .overlay(alignment: .top) { if i > 0 { RowDivider(inset: Self.side) } }
                }
            }
            .accessibilityHidden(true)
            HStack(spacing: 0) {
                ForEach(plan.days) { d in day(d).frame(width: column, height: Self.hour * CGFloat(count), alignment: .topLeading) }
            }
            .padding(.leading, Self.side)
        }
        .padding(.vertical, 6)
    }

    private func label(_ hour: Int) -> String {
        plan.calendar.date(bySettingHour: hour % 24, minute: 0, second: 0, of: plan.days[0].date).map { plan.text($0, .dateTime.hour()) } ?? "\(hour)"
    }

    private func y(_ minute: Int) -> CGFloat { CGFloat(minute - plan.hours.lowerBound * 60) / 60 * Self.hour }

    private func day(_ d: RoutineWeekPlan.Day) -> some View {
        ZStack(alignment: .topLeading) {
            Rectangle().fill(AcornColor.hairline).frame(width: 1)
            if plan.calendar.isDateInToday(d.date) {
                TimelineView(.everyMinute) { t in
                    let p = plan.calendar.dateComponents([.hour, .minute], from: t.date)
                    let at = y((p.hour ?? 0) * 60 + (p.minute ?? 0))
                    if at >= 0, at <= Self.hour * CGFloat(plan.hours.count - 1) {
                        Rectangle().fill(AcornColor.accent).frame(width: column, height: 1.5).offset(y: at)
                    }
                }
                .accessibilityHidden(true)
            }
            ForEach(d.marks) { m in
                let places = places(for: m.lanes)
                if m.lane < places { mark(m, width: (column - 3 - (places < m.lanes ? Self.rest : 0)) / CGFloat(places)) }
            }
            ForEach(crowds(d)) { c in
                Menu("+\(c.marks.count)") {
                    ForEach(c.marks) { m in Button("\(plan.time(m.entry.at)) \(store.name(routine: m.entry.routineId))") { open(m.entry.routineId) } }
                }
                .menuStyle(.button).buttonStyle(.acornLink(.acornMicro)).menuIndicator(.hidden)
                .frame(width: Self.rest, height: 22)
                .offset(x: column - 1 - Self.rest, y: y(c.beside))
                .accessibilityLabel("\(c.marks.count) more at \(plan.time(c.marks[0].entry.at))")
            }
        }
    }

    /// The room of "+2", which lists the runs that have no place.
    private static let rest: CGFloat = 26

    /// How many of the runs that meet stand side by side: only with room for
    /// a name in each.
    private func places(for lanes: Int) -> Int {
        let name: CGFloat = 60
        if lanes == 1 || CGFloat(lanes) * name <= column - 3 { return lanes }
        return max(1, Int((column - 3 - Self.rest) / name))
    }

    private struct Crowd: Identifiable {
        var marks: [RoutineWeekPlan.Mark]
        /// The minute of the run they stand next to.
        var beside: Int
        var id: String { marks[0].id }
    }

    /// The runs without a place of their own, together where they meet.
    private func crowds(_ d: RoutineWeekPlan.Day) -> [Crowd] {
        var out: [Crowd] = []
        for m in d.marks where m.lane >= places(for: m.lanes) {
            if let last = out.last?.marks.first, m.minute < last.minute + RoutineWeekPlan.height { out[out.count - 1].marks.append(m) } else { out.append(Crowd(marks: [m], beside: d.marks.last { $0.lane == 0 && $0.minute <= m.minute }?.minute ?? m.minute)) }
        }
        return out
    }

    private func mark(_ m: RoutineWeekPlan.Mark, width: CGFloat) -> some View {
        let id = m.entry.routineId, tint = store.tint(routine: id), name = store.name(routine: id)
        let status = m.entry.run?.status
        return Button { open(id) } label: {
            HStack(spacing: 3) {
                RoundedRectangle(cornerRadius: 1.5).fill(tint).frame(width: 3)
                if let status { RunMark(status: status).font(.system(size: 9)) }
                if width > 34 { Text(name).font(.acornMicro).foregroundStyle(AcornColor.ink).lineLimit(1) }
                Spacer(minLength: 0)
            }
            .padding(.horizontal, 3).padding(.vertical, 3)
            .frame(width: width - 2, height: 22)
            .background(tint.opacity(status == nil ? 0.16 : 0.07), in: RoundedRectangle(cornerRadius: Radius.xs, style: .continuous))
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .offset(x: 2 + CGFloat(m.lane) * width, y: y(m.minute))
        .help("\(plan.time(m.entry.at)) \(name)\(status.map { ", " + $0.weekWord.insideSentence } ?? "")")
        .accessibilityLabel("\(name), \(plan.text(m.entry.at, .dateTime.weekday(.wide).hour().minute()))\(status.map { ", " + $0.weekWord } ?? "")")
    }
}

// MARK: - Days

private struct RoutineWeekDays: View {
    var plan: RoutineWeekPlan
    var open: (String) -> Void
    @Environment(AcornStore.self) private var store

    var body: some View {
        VStack(alignment: .leading, spacing: 16) {
            ForEach(plan.days) { d in
                VStack(alignment: .leading, spacing: 6) {
                    HStack(spacing: 6) {
                        Text(plan.dayName(d.date)).foregroundStyle(plan.calendar.isDateInToday(d.date) ? AcornColor.accent : AcornColor.ink)
                        Text(plan.text(d.date, .dateTime.day().month(.wide))).foregroundStyle(AcornColor.inkSecondary)
                    }
                    .font(.acornCallout.weight(.semibold))
                    .accessibilityElement(children: .combine).accessibilityAddTraits(.isHeader)
                    if d.isEmpty {
                        Text("Nothing planned").font(.acornCaption).foregroundStyle(AcornColor.inkTertiary)
                    } else {
                        VStack(spacing: 0) {
                            ForEach(Array(d.bands.enumerated()), id: \.offset) { i, b in
                                if i > 0 { RowDivider(inset: 12) }
                                band(b)
                            }
                            ForEach(Array(d.marks.enumerated()), id: \.element.id) { i, m in
                                if i > 0 || !d.bands.isEmpty { RowDivider(inset: 12) }
                                mark(m, meets: m.lanes > 1)
                            }
                        }
                        .acornGroup()
                    }
                }
            }
        }
    }

    private func mark(_ m: RoutineWeekPlan.Mark, meets: Bool) -> some View {
        row(m.entry.routineId, time: plan.time(m.entry.at), detail: meets ? String(localized: "With \(m.lanes - 1) more around this time") : nil, status: m.entry.run?.status)
    }

    private func band(_ b: RoutineWeek.Band) -> some View {
        row(b.routineId, time: plan.time(b.first), detail: String(localized: "Until \(plan.time(b.last)), \(RoutineWeekPlan.every(b.everySeconds))") + (b.past ? ", " + String(localized: "\(b.count) done") : "") + (b.failed > 0 ? ", " + String(localized: "\(b.failed) failed") : ""),
            status: b.past ? (b.failed > 0 ? .error : .ok) : nil)
    }

    private func row(_ id: String, time: String, detail: String?, status: RunStatus?) -> some View {
        Button { open(id) } label: {
            HStack(spacing: 10) {
                Text(time).font(.acornCallout.monospacedDigit()).foregroundStyle(AcornColor.inkSecondary).frame(minWidth: textScaled(52), alignment: .leading)
                RoundedRectangle(cornerRadius: 1.5).fill(store.tint(routine: id)).frame(width: 3, height: 22)
                VStack(alignment: .leading, spacing: 1) {
                    Text(store.name(routine: id)).font(.acornBody).foregroundStyle(AcornColor.ink).roomyLines(1)
                    if let detail { Text(detail).font(.acornCaption).foregroundStyle(AcornColor.inkSecondary).roomyLines(1) }
                }
                Spacer(minLength: 4)
                if let status { RunMark(status: status).font(.system(size: 13)).accessibilityLabel(status.weekWord) }
                RowChevron()
            }
            .groupRow(vertical: 9)
            .contentShape(Rectangle())
        }
        .buttonStyle(.acornRow)
        .accessibilityElement(children: .combine)
    }
}
