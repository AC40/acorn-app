import AcornBlob
import AcornKit
import SwiftUI

struct GroupSearch {
    var prompt: String
    @Binding var text: String
}

public struct SettingsGroup<Content: View>: View {
    var title: String?
    var footer: String?
    var search: GroupSearch?
    var content: Content

    public init(_ title: String? = nil, footer: String? = nil, @ViewBuilder content: () -> Content) {
        self.init(title, footer: footer, search: nil, content: content)
    }

    init(_ title: String?, footer: String? = nil, search: GroupSearch?, @ViewBuilder content: () -> Content) {
        self.title = title
        self.footer = footer
        self.search = search
        self.content = content()
    }

    public var body: some View {
        VStack(alignment: .leading, spacing: Space.s) {
            if title != nil || search != nil { header }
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

    @ViewBuilder
    private var header: some View {
        #if os(macOS)
        HStack(spacing: Space.m) {
            label
            if let search {
                Spacer(minLength: 0)
                SearchField(search.prompt, text: search.$text).frame(maxWidth: textScaled(200))
            }
        }
        #else
        label
        if let search { SearchField(search.prompt, text: search.$text) }
        #endif
    }

    @ViewBuilder
    private var label: some View {
        if let title { Text(title).acornSettingsLabel().padding(.horizontal, PageMetrics.rowInset) }
    }
}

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

public struct RowDivider: View {
    var inset: CGFloat
    @Environment(\.groupInset) private var groupInset
    public init(inset: CGFloat = 12) { self.inset = inset }
    public var body: some View {
        Rectangle().fill(AcornColor.hairline).frame(height: 1)
            .padding(.leading, inset < Space.m ? inset : inset + groupInset - Space.m)
            .padding(.trailing, inset >= Space.m ? max(groupInset, Space.m) : 0)
    }
}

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
