import SwiftUI

/// Every N hours / daily at / weekdays / custom cron, with a live preview.
struct ScheduleBuilder: View {
    @Binding var draft: ScheduleDraft

    var body: some View {
        PopUpPicker(String(localized: "Repeat"), selection: Binding(get: { draft.mode }, set: { setMode($0) })) {
            ForEach(ScheduleDraft.Mode.allCases) { Text($0.title).tag($0) }
        }
        switch draft {
        case .everyHours(let h):
            Stepper(value: Binding(get: { h }, set: { draft = .everyHours(max(1, min(24, $0))) }), in: 1...24) {
                Text(h == 1 ? "Every hour" : "Every \(h) hours")
            }
        case .everyMinutes(let m):
            Stepper(value: Binding(get: { m }, set: { draft = .everyMinutes(max(5, $0)) }), in: 5...720, step: 5) {
                Text("Every \(m) minutes")
            }
        case .dailyAt(let h, let m):
            DatePicker("At", selection: timeBinding(h, m) { draft = .dailyAt(hour: $0, minute: $1) }, displayedComponents: .hourAndMinute)
        case .weekly(let days, let h, let m):
            WeekdayPicker(days: Binding(get: { days }, set: { draft = .weekly(days: $0, hour: h, minute: m) }))
            DatePicker("At", selection: timeBinding(h, m) { draft = .weekly(days: days, hour: $0, minute: $1) }, displayedComponents: .hourAndMinute)
        case .custom(let cron):
            TextField("Cron", text: Binding(get: { cron }, set: { draft = .custom(cron: $0) }), prompt: Text("0 */4 * * *"))
                .font(.acornMono)
                .autocorrectionDisabled()
            Text("Minute, hour, day of month, month, day of week.").font(.acornCaption).foregroundStyle(AcornColor.inkTertiary)
        case .once(let date):
            DatePicker("On", selection: Binding(get: { date }, set: { draft = .once($0) }), in: Date()...)
        }
        // An interval says everything in its own row; a time of day also needs the zone.
        if !draft.isInterval {
        HStack(spacing: 6) {
            Image(systemName: "calendar.badge.clock").foregroundStyle(AcornColor.accent)
            Text(draft.humanText).font(.acornCallout.weight(.medium)).foregroundStyle(AcornColor.ink)
            Spacer()
            Text(TimeZone.current.localizedName(for: .shortGeneric, locale: .current) ?? "").font(.acornMicro).foregroundStyle(AcornColor.inkTertiary)
        }
        .accessibilityElement(children: .combine)
        }
    }

    func setMode(_ mode: ScheduleDraft.Mode) {
        switch mode {
        case .interval: draft = .everyHours(4)
        case .daily: draft = .dailyAt(hour: 8, minute: 0)
        case .weekly: draft = .weekly(days: [1, 2, 3, 4, 5], hour: 9, minute: 0)
        case .custom: draft = .custom(cron: (draft.schedule().cron) ?? "0 */4 * * *")
        case .once: draft = .once(Date().addingTimeInterval(3600))
        }
    }

    func timeBinding(_ h: Int, _ m: Int, set: @escaping (Int, Int) -> Void) -> Binding<Date> {
        Binding(get: {
            Calendar.current.date(bySettingHour: h, minute: m, second: 0, of: Date()) ?? Date()
        }, set: { d in
            let c = Calendar.current.dateComponents([.hour, .minute], from: d)
            set(c.hour ?? 0, c.minute ?? 0)
        })
    }
}

struct WeekdayPicker: View {
    @Binding var days: Set<Int>
    var body: some View {
        let symbols = Calendar.current.veryShortWeekdaySymbols // Sunday first
        HStack(spacing: 6) {
            ForEach(1...7, id: \.self) { d in
                let on = days.contains(d)
                Button {
                    if on { if days.count > 1 { days.remove(d) } } else { days.insert(d) }
                    Haptics.selection()
                } label: {
                    Text(symbols[d % 7])
                        .font(.acornCallout.weight(.semibold))
                        .frame(width: textScaled(30), height: textScaled(30))
                        .foregroundStyle(on ? AcornColor.onAccent : AcornColor.inkSecondary)
                        .background(on ? AcornColor.accent : AcornColor.control, in: Circle())
                }
                .buttonStyle(.plain)
                .accessibilityLabel(Calendar.current.weekdaySymbols[d % 7])
                .accessibilityAddTraits(on ? .isSelected : [])
            }
        }
    }
}
