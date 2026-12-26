import AcornKit
import SwiftUI

extension PageColumnOption {
    var tint: Color {
        switch color {
        case "blue": AcornColor.sky
        case "green": AcornColor.moss
        case "yellow": AcornColor.amber
        case "purple": AcornColor.plum
        case "red": AcornColor.rust
        default: AcornColor.inkTertiary
        }
    }
}

extension PageColumnType {
    var symbol: String {
        switch self {
        case .text: "textformat"
        case .number: "number"
        case .date: "calendar"
        case .choice: "tag"
        case .checkbox: "checkmark.square"
        case .person: "person"
        case .link: "link"
        }
    }
}

/// A choice: its colour as a dot, its name in the text colour, so it reads
/// in every theme.
struct OptionPill: View {
    var option: PageColumnOption
    var isOn = true

    var body: some View {
        HStack(spacing: 5) {
            Circle().fill(option.tint).frame(width: 7, height: 7)
            Text(option.name).font(.acornCaption.weight(.medium)).foregroundStyle(isOn ? AcornColor.ink : AcornColor.inkSecondary).lineLimit(1)
        }
        .padding(.horizontal, 8).padding(.vertical, 3)
        .acornPill(isOn ? option.tint.opacity(0.14) : .clear, stroke: isOn ? .clear : AcornColor.hairlineStrong)
        .accessibilityElement(children: .ignore).accessibilityLabel(option.name)
    }
}

/// The heading of a group: its value, and how many rows have it.
struct GroupLabel: View {
    var group: DataGroup

    var body: some View {
        HStack(spacing: 7) {
            if let option = group.option { OptionPill(option: option) } else {
                Text(group.title).font(.acornCaption.weight(.semibold)).foregroundStyle(AcornColor.inkSecondary).lineLimit(1)
            }
            Text("\(group.count)").font(.acornCaption.monospacedDigit()).foregroundStyle(AcornColor.inkTertiary)
        }
    }
}

/// The box of a checkbox cell.
struct CheckMark: View {
    var on: Bool
    var size: CGFloat = 15
    var body: some View {
        Image(systemName: on ? "checkmark.square.fill" : "square")
            .font(.system(size: size)).foregroundStyle(on ? AcornColor.moss : AcornColor.inkTertiary)
            .contentTransition(.symbolEffect(.replace))
    }
}

/// A value as it reads in a table, on a card or in a list.
struct DataValueView: View {
    var column: PageColumn
    var value: JSONValue?
    var font: Font = .acornCallout
    var lines = 1

    var body: some View {
        switch column.type {
        case .checkbox: CheckMark(on: value == true)
        case .choice:
            if let o = column.option(value?.stringValue) { OptionPill(option: o) }
        case .link:
            Text(DataCells.display(column, value)).font(font).foregroundStyle(AcornColor.accent).lineLimit(1).truncationMode(.middle)
        case .number:
            Text(DataCells.display(column, value)).font(font.monospacedDigit()).foregroundStyle(AcornColor.ink).lineLimit(1)
        default:
            Text(DataCells.display(column, value).replacingOccurrences(of: "\n", with: " ")).font(font).foregroundStyle(AcornColor.ink)
                .lineLimit(lines).minimumScaleFactor(lines > 1 ? 0.85 : 1).multilineTextAlignment(.leading)
        }
    }
}

/// The choices of a column in a popover: arrows and Return on the Mac.
struct OptionPicker: View {
    var column: PageColumn
    var value: String?
    var pick: (String?) -> Void
    @State private var at = 0
    @FocusState private var focused: Bool

    private var list: [String?] { column.liveOptions.map(\.id) + [nil] }

    var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 1) {
                ForEach(Array(list.enumerated()), id: \.offset) { i, id in
                    Button { pick(id) } label: {
                        HStack(spacing: 8) {
                            if let o = column.option(id) { OptionPill(option: o) } else { Text("None").font(.acornCallout).foregroundStyle(AcornColor.inkSecondary) }
                            Spacer(minLength: 16)
                            if id == value { Image(systemName: "checkmark").font(.system(size: 11, weight: .semibold)).foregroundStyle(AcornColor.accent) }
                        }
                        .padding(.horizontal, 8).padding(.vertical, rowPadding)
                        .background(i == at && focused ? AcornColor.hairline : .clear, in: RoundedRectangle(cornerRadius: Radius.s, style: .continuous))
                        .contentShape(Rectangle())
                    }
                    .buttonStyle(.plain)
                    .accessibilityAddTraits(id == value ? .isSelected : [])
                }
            }
            .padding(6)
        }
        .scrollBounceBehavior(.basedOnSize)
        .frame(minWidth: 190, maxHeight: 320)
        .fixedSize(horizontal: true, vertical: true)
        #if os(macOS)
        .focusable().focused($focused).focusEffectDisabled()
        .onKeyPress(.upArrow) { at = max(0, at - 1); return .handled }
        .onKeyPress(.downArrow) { at = min(list.count - 1, at + 1); return .handled }
        .onKeyPress(.return) { pick(list[at]); return .handled }
        .onAppear { focused = true }
        #endif
        .onAppear { at = list.firstIndex { $0 == value } ?? 0 }
        .presentationCompactAdaptation(.popover)
    }

    private var rowPadding: CGFloat {
        #if os(macOS)
        4
        #else
        9
        #endif
    }
}

/// A day, with a time if the user wants one.
struct DateEditor: View {
    var value: String?
    var save: (String?) -> Void
    @State private var date = Date.now
    @State private var hasTime = false

    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            DatePicker("Date", selection: $date, displayedComponents: hasTime ? [.date, .hourAndMinute] : [.date])
                .datePickerStyle(.graphical).labelsHidden()
                .environment(\.calendar, DataCells.calendar)
            Toggle("Time", isOn: $hasTime).font(.acornCallout).toggleStyle(.switch).tint(AcornColor.moss).controlSize(.small).spokenAsOneSwitch()
            HStack {
                Button("Clear") { save(nil) }.buttonStyle(.acornSecondary(small: true))
                Spacer()
                Button("Done") { save(text) }.buttonStyle(.acornPrimary(small: true)).keyboardShortcut(.defaultAction)
            }
        }
        .padding(12)
        .frame(width: width)
        .onAppear {
            if let v = value.flatMap(DataCells.parseDate) { (date, hasTime) = (v.date, v.hasTime) }
        }
        .presentationCompactAdaptation(.popover)
    }

    private var text: String { hasTime ? DataCells.dayTime(date) : DataCells.day(date) }
    private var width: CGFloat {
        #if os(macOS)
        250
        #else
        320
        #endif
    }
}
