import SwiftUI

/// A form that shows more than it asks: its sections look like the groups of
/// the settings pages (`SettingsGroup`). For the Mac; the iPhone keeps the
/// system's list. A form with fields to fill in stays `.grouped`, which sets
/// their labels and controls in columns.
struct PageFormStyle: FormStyle {
    func makeBody(configuration: Configuration) -> some View {
        #if os(macOS)
        ScrollView {
            VStack(alignment: .leading, spacing: 22) {
                Group(sections: configuration.content) { sections in
                    ForEach(sections) { section in
                        if !section.content.isEmpty { box(section) }
                    }
                }
            }
            .padding(20)
            .frame(maxWidth: .infinity, alignment: .leading)
        }
        #else
        Form(configuration).formStyle(.grouped)
        #endif
    }

    #if os(macOS)
    private func box(_ section: SectionConfiguration) -> some View {
        VStack(alignment: .leading, spacing: Space.s) {
            if !section.header.isEmpty { section.header.acornSectionLabel().padding(.horizontal, PageMetrics.labelInset) }
            VStack(alignment: .leading, spacing: 0) {
                ForEach(section.content) { row in
                    if row.id != section.content.first?.id { RowDivider() }
                    row.font(.acornBody)
                        .padding(.horizontal, Space.m).padding(.vertical, 10)
                        .frame(maxWidth: .infinity, alignment: .leading)
                }
            }
            .acornSurface()
            if !section.footer.isEmpty {
                section.footer.font(.acornCaption).foregroundStyle(AcornColor.inkTertiary).padding(.horizontal, Space.xs)
            }
        }
    }
    #endif
}

extension FormStyle where Self == PageFormStyle {
    static var acornPage: PageFormStyle { PageFormStyle() }
}
