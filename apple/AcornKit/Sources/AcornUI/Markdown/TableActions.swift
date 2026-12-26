import AcornKit
import SwiftUI

/// A Markdown table in a message: scrolls sideways when it is wide, can be
/// copied as Markdown, CSV or for a spreadsheet, and opened large.
struct TableBox: View {
    var header: [String]
    var alignments: [TableText.Alignment]
    var rows: [[String]]
    var size: MarkdownText
    @State private var hovering = false
    @State private var expanded = false
    @Environment(\.onPaper) private var paper

    var body: some View {
        if paper { MarkdownTableView(header: header, alignments: alignments, rows: rows, size: header.count > 6 ? .caption : size) } else { box }
    }

    private var box: some View {
        VStack(alignment: .leading, spacing: 4) {
            ScrollView(.horizontal, showsIndicators: false) {
                MarkdownTableView(header: header, alignments: alignments, rows: rows, size: size)
            }
            #if os(iOS)
            HStack(spacing: 14) {
                copyMenu
                Button { expanded = true } label: { Label("Expand", systemImage: "arrow.up.left.and.arrow.down.right") }
                    .accessibilityLabel("Expand the table")
            }
            .font(.acornCaption.weight(.medium)).foregroundStyle(AcornColor.inkSecondary)
            .buttonStyle(.plain).padding(.leading, 2).frame(minHeight: 30)
            #endif
        }
        #if os(macOS)
        // Under the table, not over its header, where the message's own bar is.
        .overlay(alignment: .bottomTrailing) {
            if hovering {
                ActionBar {
                    copyMenu
                    Button { expanded = true } label: { Image(systemName: "arrow.up.left.and.arrow.down.right") }
                        .help("Expand the table").accessibilityLabel("Expand the table")
                }
                .buttonStyle(.acornIcon(size: 24))
                .offset(y: 18)
                .transition(.opacity.animation(Motion.fade))
            }
        }
        .onHover { hovering = $0 }
        .accessibilityAction(named: "Expand the table") { expanded = true }
        #endif
        .sheet(isPresented: $expanded) { TableSheet(header: header, alignments: alignments, rows: rows) }
    }

    private var copyMenu: some View {
        TableCopyMenu(header: header, alignments: alignments, rows: rows) {
            #if os(macOS)
            Image(systemName: "doc.on.doc").font(.system(size: 11.5, weight: .medium)).frame(width: textScaled(24), height: textScaled(24)).contentShape(Rectangle())
            #else
            Label("Copy", systemImage: "doc.on.doc")
            #endif
        }
    }
}

struct TableCopyMenu<L: View>: View {
    var header: [String]
    var alignments: [TableText.Alignment]
    var rows: [[String]]
    @ViewBuilder var label: L

    var body: some View {
        Menu {
            Button("Copy for a Spreadsheet", systemImage: "tablecells") { Clipboard.copy(TableText.spreadsheet(header: plain(header), rows: rows.map(plain))) }
            Button("Copy as CSV", systemImage: "list.bullet.rectangle") { Clipboard.copy(TableText.csv(header: plain(header), rows: rows.map(plain))) }
            Button("Copy as Markdown", systemImage: "text.alignleft") {
                Clipboard.copy(TableText.markdown(header: header, alignments: alignments, rows: rows))
            }
        } label: { label }
        .menuStyle(.button).buttonStyle(.plain).menuIndicator(.hidden).fixedSize()
        .foregroundStyle(AcornColor.inkSecondary)
        .help("Copy the table")
        .accessibilityLabel("Copy the table")
    }

    /// The words of a cell, without Markdown marks.
    private func plain(_ cells: [String]) -> [String] {
        cells.map { MarkdownCache.shared.attributed($0.replacing(/<br\s*\/?>/, with: "\n")).plainWithFormulas }
    }
}

/// A table on its own, with room.
struct TableSheet: View {
    var header: [String]
    var alignments: [TableText.Alignment]
    var rows: [[String]]
    @State private var room = CGSize.zero

    private var size: String { (rows.count == 1 ? String(localized: "1 row") : String(localized: "\(rows.count) rows")) + ", " + (header.count == 1 ? String(localized: "1 column") : String(localized: "\(header.count) columns")) }

    var body: some View {
        ViewerSheet(title: String(localized: "Table"), note: size, size: CGSize(width: 1200, height: 860)) {
            TableCopyMenu(header: header, alignments: alignments, rows: rows) { Label("Copy", systemImage: "doc.on.doc").contentShape(Rectangle()) }
        } content: { table }
    }

    private var table: some View {
        ScrollView([.horizontal, .vertical]) {
            MarkdownTableView(header: header, alignments: alignments, rows: rows, size: .body, cellWidth: 460)
                .padding(20)
                // A small table stands at the top left, not in the middle.
                .frame(minWidth: room.width, minHeight: room.height, alignment: .topLeading)
        }
        .onGeometryChange(for: CGSize.self) { $0.size } action: { room = $0 }
    }
}
