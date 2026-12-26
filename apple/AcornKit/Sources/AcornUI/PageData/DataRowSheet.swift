import AcornKit
import SwiftUI

/// What the user typed and chose for a row that is not saved yet.
struct DataRowDraft {
    /// What a new row starts with: no change of the user.
    let preset: PageCells
    private var typed: [String: String] = [:]
    private var picked: PageCells
    /// What the user saw when they began to change a value.
    private(set) var seen: PageCells = [:]
    private(set) var problems: [String: String] = [:]

    init(preset: PageCells) {
        self.preset = preset
        picked = preset
    }

    var isChanged: Bool { !typed.isEmpty || picked != preset }

    func value(_ c: PageColumn, in row: PageDataRow?) -> JSONValue? {
        if let v = picked[c.id] { return v == .null ? nil : v }
        return row?.cells[c.id]
    }

    func text(_ c: PageColumn, in row: PageDataRow?) -> String { typed[c.id] ?? DataCells.editText(c, value(c, in: row)) }

    mutating func type(_ c: PageColumn, _ new: String, in row: PageDataRow?) {
        // A field says its text again when it gets the keyboard: no change yet.
        if typed[c.id] == nil, new == text(c, in: row) { return }
        see(c, in: row)
        typed[c.id] = new
    }

    mutating func pick(_ c: PageColumn, _ v: JSONValue, in row: PageDataRow?) {
        see(c, in: row)
        picked[c.id] = v
    }

    private mutating func see(_ c: PageColumn, in row: PageDataRow?) {
        problems[c.id] = nil
        if seen[c.id] == nil { seen[c.id] = row?.cells[c.id] ?? .null }
    }

    /// The cells to save; nil when a text does not fit, then `problems` says why.
    mutating func cells(_ columns: [PageColumn]) -> PageCells? {
        var out = picked
        problems = [:]
        for (id, s) in typed {
            guard let c = columns.first(where: { $0.id == id }) else { continue }
            do { out[id] = try DataCells.parse(c, s) ?? .null } catch { problems[id] = error.message }
        }
        return problems.isEmpty ? out : nil
    }
}

/// One row with all its values, to read, change or add. Values the user did
/// not touch follow changes from elsewhere while the sheet is open.
struct DataRowSheet: View {
    var table: PageTableStore
    /// nil: a new row.
    var rowId: String?
    @Environment(PageDataContext.self) private var context
    @Environment(\.dismiss) private var dismiss
    @State private var draft: DataRowDraft
    @State private var dateColumn: String?
    @FocusState private var focus: String?

    /// `preset`: what a new row starts with.
    init(table: PageTableStore, rowId: String?, preset: PageCells = [:]) {
        self.table = table
        self.rowId = rowId
        _draft = State(initialValue: DataRowDraft(preset: preset))
    }

    private var row: PageDataRow? { table.row(rowId) }
    private var readOnly: Bool { context.readOnly }
    private var columns: [PageColumn] { table.info.liveColumns }

    var body: some View {
        SheetScaffold(title, size: CGSize(width: 480, height: min(620, 210 + CGFloat(columns.count) * 48)), cancelTitle: readOnly ? String(localized: "Done") : String(localized: "Cancel"),
                      confirm: readOnly || rowId != nil && row == nil ? nil : SheetConfirm(rowId == nil ? String(localized: "Add") : String(localized: "Save"), disabled: rowId != nil && !draft.isChanged) { save() }) {
            if rowId != nil, row == nil {
                EmptyStateView(symbol: "trash", title: String(localized: "This row was deleted"), message: String(localized: "Undo the deletion under Changes to bring it back."))
                    .frame(maxWidth: .infinity, maxHeight: .infinity)
            } else {
                ScrollView {
                    VStack(alignment: .leading, spacing: 12) {
                        VStack(spacing: 0) {
                            ForEach(columns) { c in
                                if c.id != columns.first?.id { RowDivider(inset: 12) }
                                field(c)
                            }
                        }
                        .acornSurface()
                        if let row, rowId != nil { footer(row) }
                    }
                    .padding(20)
                }
                #if os(iOS)
                .scrollDismissesKeyboard(.interactively)
                #endif
            }
        }
        #if os(iOS)
        .background(AcornColor.canvas)
        .navigationBarTitleDisplayMode(.inline)
        #endif
        .onAppear { if rowId == nil { focus = DataCells.titleColumn(columns)?.id } }
        // What was typed goes only with Cancel, not with a swipe.
        .interactiveDismissDisabled(draft.isChanged)
        .accessibilityIdentifier("page.row")
    }

    private var title: String {
        rowId == nil ? String(localized: "New Row") : row.map { DataCells.title($0, columns) } ?? table.info.title
    }

    // MARK: Fields

    private func value(_ c: PageColumn) -> JSONValue? { draft.value(c, in: row) }
    private func pick(_ c: PageColumn, _ v: JSONValue) { draft.pick(c, v, in: row) }

    private func field(_ c: PageColumn) -> some View {
        VStack(alignment: .leading, spacing: 4) {
            #if os(macOS)
            HStack(alignment: .firstTextBaseline, spacing: 12) {
                label(c).frame(width: 118, alignment: .leading)
                control(c).frame(maxWidth: .infinity, alignment: .leading)
            }
            #else
            if c.type == .checkbox {
                control(c)
            } else {
                label(c)
                control(c).frame(maxWidth: .infinity, minHeight: 24, alignment: .leading)
            }
            #endif
            if let p = draft.problems[c.id] {
                Text(p).font(.acornCaption).foregroundStyle(AcornColor.rust)
            }
        }
        .padding(.horizontal, 12).padding(.vertical, 10)
        .disabled(readOnly)
    }

    private func label(_ c: PageColumn) -> some View {
        HStack(spacing: 6) {
            Image(systemName: c.type.symbol).frame(width: 18)
            Text(c.name).lineLimit(1)
        }
        .font(.acornCallout).foregroundStyle(AcornColor.inkSecondary)
            .accessibilityHidden(true)
    }

    @ViewBuilder private func control(_ c: PageColumn) -> some View {
        switch c.type {
        case .checkbox:
            Toggle(isOn: Binding(get: { value(c) == true }, set: { pick(c, $0 ? true : .null) })) {
                #if os(iOS)
                label(c)
                #endif
            }
            .toggleStyle(.switch).tint(AcornColor.moss)
            #if os(macOS)
            .labelsHidden().controlSize(.small)
            #endif
            .accessibilityLabel(c.name)
        case .choice:
            Menu {
                ForEach(c.liveOptions) { o in
                    Button { pick(c, .string(o.id)) } label: { CheckedLabel(o.name, isOn: value(c)?.stringValue == o.id) }
                }
                Divider()
                Button("None") { pick(c, .null) }
            } label: {
                HStack(spacing: 6) {
                    if let o = c.option(value(c)?.stringValue) { OptionPill(option: o) } else { Text("Choose…").font(.acornBody).foregroundStyle(AcornColor.inkTertiary) }
                    PopUpChevron()
                }
                .contentShape(Rectangle())
            }
            .menuStyle(.button).buttonStyle(.plain).menuIndicator(.hidden).fixedSize()
            .accessibilityLabel(c.name).accessibilityValue(DataCells.display(c, value(c)))
        case .date:
            Button { dateColumn = c.id } label: {
                Text(value(c) == nil ? String(localized: "Choose a day…") : DataCells.display(c, value(c))).font(.acornBody)
                    .foregroundStyle(value(c) == nil ? AcornColor.inkTertiary : AcornColor.ink).contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            .popover(isPresented: Binding(get: { dateColumn == c.id }, set: { if !$0 { dateColumn = nil } }), arrowEdge: .bottom) {
                DateEditor(value: value(c)?.stringValue) { v in
                    pick(c, v.map(JSONValue.string) ?? .null)
                    dateColumn = nil
                }
            }
            .accessibilityLabel(c.name).accessibilityValue(DataCells.display(c, value(c)))
        case .text, .number, .person, .link:
            HStack(spacing: 6) {
                TextField(c.name, text: Binding(get: { draft.text(c, in: row) }, set: { draft.type(c, $0, in: row) }), prompt: Text(readOnly ? "" : "Empty").foregroundStyle(AcornColor.inkTertiary), axis: c.type == .text ? .vertical : .horizontal)
                    .textFieldStyle(.plain).labelsHidden().font(.acornBody).foregroundStyle(AcornColor.ink)
                    .lineLimit(1...10)
                    .focused($focus, equals: c.id)
                    #if os(iOS)
                    .keyboardType(c.type == .number ? .numbersAndPunctuation : c.type == .link ? .URL : .default)
                    .textInputAutocapitalization(c.type == .link ? .never : .sentences)
                    .autocorrectionDisabled(c.type == .link || c.type == .person)
                    #endif
                    .accessibilityLabel(c.name)
                if c.type == .number, let u = c.unit { Text(u).font(.acornCallout).foregroundStyle(AcornColor.inkTertiary) }
                if c.type == .link, let url = DataCells.url(row?.cells[c.id]) {
                    Link(destination: url) { Image(systemName: "arrow.up.right.square") }.foregroundStyle(AcornColor.accent).accessibilityLabel("Open \(c.name)")
                }
            }
        }
    }

    // MARK: Saving

    private func save() {
        guard let cells = draft.cells(columns) else {
            focus = columns.first { draft.problems[$0.id] != nil }?.id
            Haptics.warning()
            return
        }
        if let rowId { table.edit(rowId, cells, seen: draft.seen) } else { table.add(cells) }
        dismiss()
    }

    private func footer(_ row: PageDataRow) -> some View {
        HStack {
            if let at = row.updatedAt {
                Text(row.updatedBy?.type == .user ? String(localized: "Changed by you \(PageTime.short(at))")
                    : row.updatedBy?.name.map { String(localized: "Changed by \($0) \(PageTime.short(at))") } ?? String(localized: "Changed \(PageTime.short(at))"))
                    .font(.acornCaption).foregroundStyle(AcornColor.inkTertiary)
            }
            Spacer()
            if !readOnly {
                Button("Delete Row", role: .destructive) { table.delete([row.id]); dismiss() }
                    .buttonStyle(.acornSecondary(small: true, tint: AcornColor.rust))
            }
        }
        .padding(.horizontal, 4)
    }
}

/// Search and filters of one view.
struct DataFilterPanel: View {
    var table: PageTableStore
    var ref: DataViewRef
    /// The filters the page itself sets.
    var fixed: [DataFilter]
    @Environment(PageDataContext.self) private var context
    @Environment(\.dismiss) private var dismiss
    @State private var column: PageColumn?
    @State private var op = DataOperator.is
    @State private var text = ""
    @State private var options: Set<String> = []
    @State private var date = Date.now
    @FocusState private var searching: Bool

    var body: some View {
        #if os(macOS)
        panel.padding(14).frame(width: 300)
        #else
        ScrollView { panel.padding(20) }
            .acornPartSheet()
            .presentationCompactAdaptation(.sheet)
        #endif
    }

    private var panel: some View {
        VStack(alignment: .leading, spacing: 12) {
            #if os(iOS)
            HStack {
                Text("Search and Filter").font(.acornHeadline).foregroundStyle(AcornColor.ink)
                Spacer()
                Button("Done") { dismiss() }.font(.acornBody.weight(.semibold))
            }
            #endif
            SearchField(String(localized: "Search the rows"), text: Binding(get: { context[ref].search }, set: { context[ref].search = $0 }))
                .focused($searching).onSubmit { dismiss() }
            if !fixed.isEmpty {
                Text("The page shows only rows where \(fixed.map(\.label).joined(separator: " and ")).")
                    .font(.acornCaption).foregroundStyle(AcornColor.inkTertiary).fixedSize(horizontal: false, vertical: true)
            }
            ForEach(context[ref].filters, id: \.self) { f in
                HStack {
                    Text(f.label).font(.acornCallout).foregroundStyle(AcornColor.ink).lineLimit(2)
                    Spacer()
                    Button { context[ref].filters.removeAll { $0 == f } } label: { Image(systemName: "xmark") }
                        .buttonStyle(.acornIcon(size: 24)).accessibilityLabel("Remove filter \(f.label)")
                }
            }
            RowDivider(inset: 0)
            HStack(spacing: 8) {
                pick(column?.name ?? String(localized: "Add a filter…"), String(localized: "Column")) {
                    ForEach(table.info.liveColumns) { c in Button(c.name, systemImage: c.type.symbol) { choose(c) } }
                }
                if let column {
                    pick(op.label(column.type), String(localized: "Condition")) {
                        ForEach(DataOperator.choices(for: column.type), id: \.self) { o in Button(o.label(column.type)) { op = o } }
                    }
                }
                Spacer(minLength: 0)
            }
            if let column {
                if op.needsValue { value(column) }
                HStack {
                    Button("Cancel") { self.column = nil }.buttonStyle(.acornSecondary(small: true))
                    Spacer()
                    Button("Add Filter") { add(column) }.buttonStyle(.acornPrimary(small: true)).disabled(made(column) == nil)
                }
            }
        }
        .animation(Motion.quick, value: column)
        .onAppear {
            #if os(macOS)
            searching = true
            #endif
        }
    }

    private var fieldPadding: CGFloat {
        #if os(macOS)
        6
        #else
        10
        #endif
    }

    private func pick(_ title: String, _ label: String, @ViewBuilder _ items: () -> some View) -> some View {
        Menu(content: items) {
            HStack(spacing: 5) {
                Text(title).font(.acornCallout.weight(.medium)).foregroundStyle(AcornColor.ink).lineLimit(1)
                PopUpChevron()
            }
            .padding(.horizontal, 10).padding(.vertical, fieldPadding).acornSurface(radius: Radius.s).contentShape(Rectangle())
        }
        .menuStyle(.button).buttonStyle(.plain).menuIndicator(.hidden)
        .accessibilityLabel(label).accessibilityValue(title)
    }

    private func choose(_ c: PageColumn) {
        column = c
        op = DataOperator.choices(for: c.type)[0]
        text = ""
        options = []
    }

    @ViewBuilder private func value(_ c: PageColumn) -> some View {
        switch c.type {
        case .choice:
            FlowLayout(spacing: 6) {
                ForEach(c.liveOptions) { o in
                    Button { if options.remove(o.name) == nil { options.insert(o.name) } } label: { OptionPill(option: o, isOn: options.contains(o.name)) }
                        .buttonStyle(.plain).accessibilityAddTraits(options.contains(o.name) ? .isSelected : [])
                }
            }
        case .date:
            DatePicker("Date", selection: $date, displayedComponents: .date).labelsHidden().environment(\.calendar, DataCells.calendar)
        default:
            TextField(c.type == .number ? "Number" : "Text", text: $text).textFieldStyle(.plain).font(.acornBody)
                .padding(.horizontal, 10).padding(.vertical, fieldPadding).acornSurface(radius: Radius.m)
                .onSubmit { add(c) }
        }
    }

    private func made(_ c: PageColumn) -> DataFilter? {
        guard op.needsValue else { return DataFilter(column: c, op: op) }
        switch c.type {
        case .choice:
            let v = c.liveOptions.map(\.name).filter(options.contains)
            return v.isEmpty ? nil : DataFilter(column: c, op: op, values: v)
        case .date: return DataFilter(column: c, op: op, values: [DataCells.day(date)])
        case .number:
            guard let v = try? DataCells.parse(c, text) else { return nil }
            return DataFilter(column: c, op: op, values: [DataCells.text(c, v)])
        default:
            let t = text.trimmingCharacters(in: .whitespaces)
            return t.isEmpty ? nil : DataFilter(column: c, op: op, values: [t])
        }
    }

    private func add(_ c: PageColumn) {
        guard let f = made(c) else { return }
        if !context[ref].filters.contains(f) { context[ref].filters.append(f) }
        column = nil
    }
}

/// What changed in a table, by whom, with Undo for each change.
struct DataHistorySheet: View {
    var table: PageTableStore
    @Environment(PageDataContext.self) private var context
    @State private var changes: [PageDataChange]?
    @State private var error: AcornError?
    @State private var hasMore = false
    /// The earlier changes did not come. It shows in their place, at the end.
    @State private var moreError: AcornError?
    @State private var busy: String?
    @State private var note: String?

    var body: some View {
        SheetScaffold(String(localized: "Changes in \(table.info.title)"), size: CGSize(width: 540, height: 580), cancelTitle: String(localized: "Done")) {
            ScrollView {
                VStack(alignment: .leading, spacing: 12) {
                    Text("The last 300 changes are kept. Undo takes back one change and leaves newer ones alone.")
                        .font(.acornCallout).foregroundStyle(AcornColor.inkSecondary).fixedSize(horizontal: false, vertical: true)
                    if let note { Text(note).font(.acornCallout).foregroundStyle(AcornColor.rust).fixedSize(horizontal: false, vertical: true) }
                    if let changes {
                        LazyVStack(spacing: 0) {
                            ForEach(changes) { c in
                                if c.id != changes.first?.id { RowDivider(inset: 12) }
                                line(c)
                            }
                        }
                        .acornSurface()
                        if let moreError {
                            ErrorMessageView(moreError, retry: { Task { await more() } })
                        } else if hasMore {
                            Button("Show Earlier Changes") { Task { await more() } }.buttonStyle(.acornSecondary(small: true)).frame(maxWidth: .infinity)
                        }
                    } else if let error {
                        ErrorMessageView(error, retry: { Task { await load() } })
                    } else { SkeletonRows(count: 4, avatar: false) }
                }
                .padding(20)
            }
            #if os(iOS)
            .navigationBarTitleDisplayMode(.inline)
            #endif
        }
        .task(id: table.info.rev) { await load() }
    }

    private func line(_ c: PageDataChange) -> some View {
        HStack(alignment: .top, spacing: 10) {
            VStack(alignment: .leading, spacing: 3) {
                Text(c.summary).font(.acornCallout.weight(.medium)).foregroundStyle(c.undoneBy == nil ? AcornColor.ink : AcornColor.inkTertiary)
                    .strikethrough(c.undoneBy != nil, color: AcornColor.inkTertiary).fixedSize(horizontal: false, vertical: true)
                if c.details.count > 1 {
                    ForEach(Array(c.details.prefix(4).enumerated()), id: \.offset) { _, d in
                        Text("\(d.column): \(d.from.isEmpty ? String(localized: "empty") : d.from) → \(d.to.isEmpty ? String(localized: "empty") : d.to)").font(.acornCaption).foregroundStyle(AcornColor.inkSecondary).lineLimit(1)
                    }
                    if c.details.count > 4 { Text("and \(c.details.count - 4) more").font(.acornCaption).foregroundStyle(AcornColor.inkTertiary) }
                }
                Text(who(c) + " · " + PageTime.short(c.createdAt)).font(.acornCaption).foregroundStyle(AcornColor.inkTertiary)
            }
            Spacer(minLength: 6)
            if c.undoneBy != nil {
                Text("Undone").font(.acornCaption).foregroundStyle(AcornColor.inkTertiary)
            } else if c.canUndo {
                Button { undo(c) } label: { if busy == c.id { ProgressView().controlSize(.small) } else { Text(c.kind == "undo" ? "Do Again" : "Undo") } }
                    .buttonStyle(.acornSecondary(small: true)).disabled(busy != nil)
                    .accessibilityLabel("Undo: \(c.summary)")
            }
        }
        .padding(.horizontal, 12).padding(.vertical, 10)
    }

    private func who(_ c: PageDataChange) -> String {
        if c.via == "page" { return String(localized: "You, through the page") }
        return c.author?.type == .user ? String(localized: "You") : c.author?.name ?? String(localized: "The bot")
    }

    private func load() async {
        do {
            let page = try await context.data.changes(table)
            (changes, hasMore, error, moreError) = (page.items, page.hasMore, nil, nil)
        } catch { self.error = AcornError.from(error) }
    }

    private func more() async {
        guard let last = changes?.last else { return }
        do {
            let page = try await context.data.changes(table, before: last.rev)
            // A second click, or a list that was read anew meanwhile.
            guard changes?.last?.id == last.id else { return }
            changes?.append(contentsOf: page.items)
            (hasMore, moreError) = (page.hasMore, nil)
        } catch { moreError = AcornError.from(error) }
    }

    private func undo(_ c: PageDataChange) {
        busy = c.id
        Task {
            defer { busy = nil }
            do {
                let kept = try await table.undo(c.id).kept ?? 0
                note = kept == 0 ? nil : kept == 1 ? String(localized: "One value stays, because it changed again since then.") : String(localized: "\(kept) values stay, because they changed again since then.")
                await load()
            } catch { note = AcornError.from(error).message }
        }
    }
}
