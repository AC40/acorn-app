import SwiftUI

/// A Markdown table in a message: scrolls sideways when it is wide, can be
/// copied as Markdown, CSV or for a spreadsheet, and opened large.
struct TableBox: View {
    var header: [String]
    var alignments: [MarkdownAlignment]
    var rows: [[String]]
    var font: Font
    @State private var hovering = false
    @State private var expanded = false

    var body: some View {
        VStack(alignment: .leading, spacing: 4) {
            ScrollView(.horizontal, showsIndicators: false) {
                MarkdownTableView(header: header, alignments: alignments, rows: rows, font: font, scrolls: false)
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
    var alignments: [MarkdownAlignment]
    var rows: [[String]]
    @ViewBuilder var label: L

    var body: some View {
        Menu {
            Button("Copy for a Spreadsheet", systemImage: "tablecells") { Clipboard.copy(TableText.spreadsheet(header: plain(header), rows: rows.map(plain))) }
            Button("Copy as CSV", systemImage: "list.bullet.rectangle") { Clipboard.copy(TableText.csv(header: plain(header), rows: rows.map(plain))) }
            Button("Copy as Markdown", systemImage: "text.alignleft") {
                Clipboard.copy(TableText.markdown(header: header, alignments: alignments.map { $0 == .center ? .center : $0 == .trailing ? .trailing : .leading }, rows: rows))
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
    var alignments: [MarkdownAlignment]
    var rows: [[String]]
    @Environment(\.dismiss) private var dismiss
    @State private var room = CGSize.zero

    private var size: String { "\(rows.count) row\(rows.count == 1 ? "" : "s"), \(header.count) column\(header.count == 1 ? "" : "s")" }

    var body: some View {
        #if os(macOS)
        VStack(spacing: 0) {
            HStack(spacing: 10) {
                VStack(alignment: .leading, spacing: 1) {
                    Text("Table").font(.acornTitle).foregroundStyle(AcornColor.ink)
                    Text(size).font(.acornCaption).foregroundStyle(AcornColor.inkTertiary)
                }
                Spacer()
                copy
                Button("Done") { dismiss() }.buttonStyle(.acornSecondary(small: true)).keyboardShortcut(.cancelAction)
            }
            .padding(.horizontal, 20).padding(.vertical, 14)
            Divider()
            table
        }
        .background(AcornColor.canvas)
        .macSheetFrame(width: 1200, height: 860, minWidth: 560, minHeight: 360)
        #else
        NavigationStack {
            table
                .background(AcornColor.canvas)
                .navigationTitle(size)
                .navigationBarTitleDisplayMode(.inline)
                .toolbar {
                    ToolbarItem(placement: .cancellationAction) { Button("Done") { dismiss() } }
                    ToolbarItem(placement: .primaryAction) { copy }
                }
        }
        #endif
    }

    private var copy: some View {
        TableCopyMenu(header: header, alignments: alignments, rows: rows) { Label("Copy", systemImage: "doc.on.doc").contentShape(Rectangle()) }
    }

    private var table: some View {
        ScrollView([.horizontal, .vertical]) {
            MarkdownTableView(header: header, alignments: alignments, rows: rows, font: .acornBody, scrolls: false, cellWidth: 460)
                .padding(20)
                // A small table stands at the top left, not in the middle.
                .frame(minWidth: room.width, minHeight: room.height, alignment: .topLeading)
        }
        .onGeometryChange(for: CGSize.self) { $0.size } action: { room = $0 }
    }
}
