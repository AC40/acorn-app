import AcornBlob
import AcornKit
import SwiftUI

/// A titled group used in settings and inspectors.
public struct SettingsGroup<Content: View>: View {
    var title: String?
    var footer: String?
    var content: Content

    public init(_ title: String? = nil, footer: String? = nil, @ViewBuilder content: () -> Content) {
        self.title = title
        self.footer = footer
        self.content = content()
    }

    public var body: some View {
        VStack(alignment: .leading, spacing: Space.s) {
            if let title { Text(title).acornSettingsLabel().padding(.horizontal, PageMetrics.rowInset) }
            VStack(alignment: .leading, spacing: 0) { content }
                .environment(\.settingsGroupTitle, title)
                .frame(maxWidth: .infinity, alignment: .leading)
                .acornGroup()
                .modifier(SettingsMark(group: title))
            if let footer {
                Text(markdown: footer).font(.acornCaption).foregroundStyle(PageMetrics.footerInk).padding(.horizontal, PageMetrics.rowInset)
            }
        }
    }
}

/// A row inside a SettingsGroup.
public struct SettingsRow<Trailing: View>: View {
    var icon: String?
    var iconTint: Color
    var title: String
    var subtitle: String?
    var trailing: Trailing
    @Environment(\.dynamicTypeSize) private var typeSize

    public init(icon: String? = nil, iconTint: Color = AcornColor.accent, title: String, subtitle: String? = nil, @ViewBuilder trailing: () -> Trailing = { EmptyView() }) {
        self.icon = icon
        self.iconTint = iconTint
        self.title = title
        self.subtitle = subtitle
        self.trailing = trailing()
    }

    public var body: some View {
        Group {
            if typeSize.isAccessibilitySize {
                // As in the system's forms: beside a title of this size a
                // choice has no room for a whole word, a switch has.
                Group(subviews: trailing) { all in row(all, isBelow: all.contains { $0.containerValues.isChoice }) }
            } else {
                row(trailing, isBelow: false)
            }
        }
        .environment(\.popUpsAreDrawn, true)
        .padding(.horizontal, PageMetrics.rowInset)
        .padding(.vertical, Space.s + 2)
        .frame(minHeight: PageMetrics.rowHeight)
        .contentShape(Rectangle())
        .settingsMark(title)
    }

    private func row(_ trailing: some View, isBelow: Bool) -> some View {
        HStack(spacing: Space.m) {
            if let icon {
                SymbolTile(icon, tint: iconTint)
            }
            VStack(alignment: .leading, spacing: 2) {
                Text(title).font(.acornBody).foregroundStyle(AcornColor.ink)
                if let subtitle { FoldingText(subtitle, lines: typeSize.isAccessibilitySize ? 8 : 3).font(.acornCaption).foregroundStyle(AcornColor.inkSecondary) }
                if isBelow { trailing }
            }
            .frame(maxWidth: isBelow ? .infinity : nil, alignment: .leading)
            if !isBelow {
                Spacer(minLength: Space.s)
                trailing
            }
        }
    }
}

/// A form row inside a SettingsGroup: a fixed label column, then the field.
struct LabeledField<Field: View>: View {
    var label: String
    var field: Field

    init(_ label: String, @ViewBuilder field: () -> Field) {
        self.label = label
        self.field = field()
    }

    var body: some View {
        HStack(alignment: .firstTextBaseline, spacing: Space.m) {
            Text(label).font(.acornCallout).foregroundStyle(AcornColor.inkSecondary).frame(width: textScaled(72), alignment: .leading)
            field.environment(\.popUpsAreDrawn, true).frame(maxWidth: .infinity, alignment: .leading)
        }
        .padding(.horizontal, Space.m)
        .padding(.vertical, Space.s + 3)
    }
}

/// A hairline divider inset to line up with row text.
public struct RowDivider: View {
    var inset: CGFloat
    @Environment(\.groupInset) private var groupInset
    /// `inset` counts from a row with 12 points of room; a group with more
    /// room (`acornGroup` on the iPhone) moves the line along with the text.
    public init(inset: CGFloat = 12) { self.inset = inset }
    public var body: some View {
        Rectangle().fill(AcornColor.hairline).frame(height: 1)
            .padding(.leading, inset < Space.m ? inset : inset + groupInset - Space.m)
            // It ends where the text ends, as in the system's lists.
            .padding(.trailing, inset >= Space.m ? max(groupInset, Space.m) : 0)
    }
}

/// The last row of a list of settings: adds one more.
struct AddRow: View {
    var title: String
    var action: () -> Void
    init(_ title: String, action: @escaping () -> Void) {
        self.title = title
        self.action = action
    }

    var body: some View {
        Button(action: action) {
            Label(title, systemImage: "plus").font(.acornCallout.weight(.medium)).foregroundStyle(AcornColor.accent)
                .frame(maxWidth: .infinity, alignment: .leading).groupRow(vertical: 12)
        }
        .buttonStyle(.acornRow)
    }
}

/// A form field for text that runs over several lines. A macOS form puts a
/// field to the right of its label and right-aligns the text, which reads
/// badly over more than one line, so here the label sits above the text.
struct FormTextArea: View {
    let label: String
    @Binding var text: String
    let prompt: String
    let lines: ClosedRange<Int>

    init(_ label: String, text: Binding<String>, prompt: String = "", lines: ClosedRange<Int> = 3...8) {
        self.label = label
        self._text = text
        self.prompt = prompt
        self.lines = lines
    }

    var body: some View {
        #if os(macOS)
        VStack(alignment: .leading, spacing: 6) {
            Text(label)
            TextField(label, text: $text, prompt: Text(prompt), axis: .vertical)
                .labelsHidden()
                .textFieldStyle(.plain)
                .multilineTextAlignment(.leading)
                .lineLimit(lines)
                .foregroundStyle(AcornColor.inkSecondary)
                .frame(maxWidth: .infinity, alignment: .leading)
        }
        .accessibilityElement(children: .contain)
        #else
        TextField(label, text: $text, prompt: Text(prompt), axis: .vertical).lineLimit(lines)
        #endif
    }
}

/// The top of a page: its name, one line of explanation, and what can be
/// added there. The iPhone shows the name and the button in its own bar.
struct PageHeader<Actions: View>: View {
    var title: String
    var text: String?
    var actions: Actions
    init(_ title: String, _ text: String? = nil, @ViewBuilder actions: () -> Actions) {
        self.title = title
        self.text = text
        self.actions = actions()
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 4) {
            if PageMetrics.showsDisplayTitle {
                HStack(alignment: .firstTextBaseline) {
                    Text(title).font(.acornDisplay(26)).accessibilityAddTraits(.isHeader)
                    Spacer(minLength: 12)
                    actions
                }
            }
            if let text {
                // No fixed height here: on a page that doesn't scroll, the text
                // at its narrowest would push the window's contents out of it.
                Text(text).font(.acornBody).foregroundStyle(AcornColor.inkSecondary)
                    .contentTransition(.opacity)
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
    }
}

extension PageHeader where Actions == EmptyView {
    init(_ title: String, _ text: String? = nil) { self.init(title, text) { EmptyView() } }
}
