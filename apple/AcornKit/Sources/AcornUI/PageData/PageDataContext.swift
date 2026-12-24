import AcornKit
import SwiftUI

extension EnvironmentValues {
    /// Set on an open page: its `acorn` blocks show live data.
    @Entry var pageData: PageDataContext?
    /// Drawing for a file (PDF): no controls, no scrolling, every row.
    @Entry var pageDataPrint = false
}

/// What the user set on one view of a page: it lasts while the app runs. The
/// bot can make it part of the page.
struct DataViewState: Equatable {
    var search = ""
    var filters: [DataFilter] = []
    /// nil: as the page says.
    var sort: DataSort?
    var isPlain: Bool { search.isEmpty && filters.isEmpty && sort == nil }
}

/// One view of a table: a block of the page, or a whole table from the menu.
struct DataViewRef: Hashable, Identifiable {
    var spec: DataViewSpec
    var tableId: String
    var key: String { tableId + "|" + "\(spec.hashValue)" }
    var id: Self { self }
}

enum DataSheet: Identifiable {
    case row(PageTableStore, String)
    case add(PageTableStore, PageCells)
    case history(PageTableStore)

    var id: String {
        switch self {
        case .row(let t, let r): "row-\(t.id)-\(r)"
        case .add(let t, _): "add-\(t.id)"
        case .history(let t): "history-\(t.id)"
        }
    }
}

/// The data of an open page and what its views share.
@Observable
final class PageDataContext {
    let data: PageDataStore
    /// An earlier version of the page: shows, but changes nothing.
    let readOnly: Bool
    var sheet: DataSheet?
    /// The view that fills the page.
    var expanded: DataViewRef?
    /// A button that waits for the user to agree.
    var asking: PageAction?
    private(set) var pressing: Set<String> = []
    private var states: [String: DataViewState]
    @ObservationIgnored private var answer: ((Bool) -> Void)?
    @ObservationIgnored weak var undoManager: UndoManager?
    @ObservationIgnored let bridge = PageBridgeHost()

    private static var remembered: [String: [String: DataViewState]] = [:]

    init(pageId: String, store: AcornStore, readOnly: Bool = false) {
        data = PageDataStore(pageId: pageId, store: store)
        self.readOnly = readOnly
        states = Self.remembered[pageId] ?? [:]
        data.onOwnChange = { [weak self] table, change in self?.offerUndo(table, change.id) }
        data.onTableChange = { [weak self] table in self?.bridge.changed(table.info.name) }
        bridge.session = PageBridgeSession(data: data) { [weak self] action in await self?.agree(action) ?? false }
    }

    subscript(ref: DataViewRef) -> DataViewState {
        get { states[ref.key] ?? DataViewState() }
        set {
            states[ref.key] = newValue.isPlain ? nil : newValue
            Self.remembered[data.pageId] = states
        }
    }

    // MARK: ⌘Z

    /// Puts a change on the window's undo list, so Edit ▸ Undo, ⌘Z and a
    /// shake of the iPhone take it back.
    private func offerUndo(_ table: PageTableStore, _ changeId: String) {
        guard let undoManager else { return }
        undoManager.registerUndo(withTarget: self) { me in
            MainActor.assumeIsolated { me.takeBack(table, changeId, undoManager) }
        }
        undoManager.setActionName("Change of “\(table.info.title)”")
    }

    private func takeBack(_ table: PageTableStore, _ changeId: String, _ manager: UndoManager) {
        // Undoing the undo does the change again. Its id is known only when
        // the server answered, so the redo looks it up.
        let box = ChangeBox()
        manager.registerUndo(withTarget: self) { me in
            MainActor.assumeIsolated { if let id = box.id { me.takeBack(table, id, manager) } }
        }
        Task {
            do { box.id = try await table.undo(changeId).change?.id } catch {
                data.notice = PageDataNotice(.failed, AcornError.from(error).message)
            }
        }
    }

    private final class ChangeBox { var id: String? }

    // MARK: Buttons

    func press(_ action: PageAction) {
        guard !readOnly, !pressing.contains(action.key) else { return }
        Task {
            if !action.confirmed { guard await agree(action) else { return } }
            pressing.insert(action.key)
            defer { pressing.remove(action.key) }
            do {
                try await data.press(action, confirm: !action.confirmed)
                Haptics.tap()
            } catch {
                data.notice = PageDataNotice(.failed, AcornError.from(error).message)
                await data.refresh()
            }
        }
    }

    /// Shows what a button does and waits for the answer.
    private func agree(_ action: PageAction) async -> Bool {
        guard asking == nil else { return false }
        return await withCheckedContinuation { c in
            answer = { c.resume(returning: $0) }
            asking = action
        }
    }

    func reply(_ yes: Bool) {
        let a = answer
        answer = nil
        asking = nil
        a?(yes)
    }

    /// Every table with its rows, for a file.
    func loadAll() async {
        for t in data.liveTables { await t.load() }
    }

    func exportTable(_ name: String?) -> PageExport.Table? {
        data.table(name).flatMap { $0.info.deleted || !$0.isLoaded ? nil : ($0.info, $0.rows) }
    }

    /// A table on its own, from the page's menu.
    func open(_ table: PageTableStore) {
        expanded = DataViewRef(spec: DataViewSpec(kind: .table, data: table.info.name), tableId: table.id)
    }

    func saveCSV(_ table: PageTableStore, _ rows: [PageDataRow]? = nil, columns: [PageColumn]? = nil) {
        do {
            // The mark at the start tells Excel that the file is UTF-8.
            let text = "\u{FEFF}" + PageExport.csv(table.info, rows ?? table.rows, columns: columns)
            FileExport.saveOrShare(try FileExport.temporaryFile(Data(text.utf8), name: table.info.name + ".csv"))
        } catch { data.notice = PageDataNotice(.failed, AcornError.from(error).message) }
    }
}

/// Puts the page's data around its content: the view that fills the page,
/// the sheets, the question before a button's first run, and messages.
struct PageDataHost: ViewModifier {
    var context: PageDataContext?
    var pageTitle: String
    @Environment(\.undoManager) private var undoManager
    @Environment(AcornStore.self) private var store

    func body(content: Content) -> some View {
        ZStack {
            // The page stays, so that it is at the same place when the user comes back.
            content
                .opacity(context?.expanded == nil ? 1 : 0)
                .allowsHitTesting(context?.expanded == nil)
                .accessibilityHidden(context?.expanded != nil)
                #if os(macOS)
                .disabled(context?.expanded != nil)
                #endif
            if let context, let ref = context.expanded {
                DataFullView(ref: ref, pageTitle: pageTitle)
                    .transition(.opacity)
            }
        }
        .animation(Motion.fade, value: context?.expanded)
        .environment(\.pageData, context)
        .overlay(alignment: .bottom) {
            if let context, let n = context.data.notice {
                DataNoticeBar(notice: n) { if context.data.notice == n { context.data.notice = nil } }
                    .id(n.id)
                    .padding(.horizontal, 16).padding(.bottom, 18)
                    .transition(.riseFromBelow)
            }
        }
        .animation(Motion.gentle(Motion.standard), value: context?.data.notice)
        .sheet(item: Binding(get: { context?.sheet }, set: { context?.sheet = $0 })) { s in
            Group {
                switch s {
                case .row(let t, let id): DataRowSheet(table: t, rowId: id)
                case .add(let t, let cells): DataRowSheet(table: t, rowId: nil, preset: cells)
                case .history(let t): DataHistorySheet(table: t)
                }
            }
            .environment(\.pageData, context)
            .environment(store)
        }
        .alert(context?.asking.map { "\($0.label)?" } ?? "", isPresented: Binding(get: { context?.asking != nil }, set: { if !$0 { context?.reply(false) } }),
               presenting: context?.asking) { _ in
            Button("Go Ahead") { context?.reply(true) }
            Button("Cancel", role: .cancel) { context?.reply(false) }
        } message: { a in
            Text(a.does + "\n\nAcorn asks only the first time.")
        }
        .onChange(of: undoManager, initial: true) { _, m in context?.undoManager = m }
        .onChange(of: context == nil) { context?.undoManager = undoManager }
        .onDisappear { context?.data.stop() }
    }
}

/// A short message over the page, with one thing to do about it.
struct DataNoticeBar: View {
    var notice: PageDataNotice
    var close: () -> Void

    var body: some View {
        HStack(spacing: 10) {
            Image(systemName: symbol).foregroundStyle(tint).accessibilityHidden(true)
            Text(notice.text).font(.acornCallout).foregroundStyle(AcornColor.ink).fixedSize(horizontal: false, vertical: true)
            if let title = notice.actionTitle {
                Button(title) { notice.action?(); close() }
                    .buttonStyle(.acornLink(.acornCallout))
            }
            Button(action: close) { Image(systemName: "xmark") }
                .buttonStyle(.acornIcon(size: 22)).accessibilityLabel("Close message")
        }
        .padding(.leading, 14).padding(.trailing, 8).padding(.vertical, 8)
        .acornFloating(radius: Radius.l)
        .frame(maxWidth: 520)
        .accessibilityElement(children: .contain)
        .task {
            Speak.now(notice.text)
            // What needs an answer stays; the rest leaves by itself.
            guard notice.kind == .info || notice.kind == .undoable else { return }
            try? await Task.sleep(for: .seconds(7))
            if !Task.isCancelled { close() }
        }
    }

    private var symbol: String {
        switch notice.kind {
        case .info: "info.circle"
        case .undoable: "trash"
        case .conflict: "person.2"
        case .failed: "exclamationmark.triangle"
        }
    }

    private var tint: Color {
        switch notice.kind {
        case .info, .undoable: AcornColor.inkSecondary
        case .conflict: AcornColor.amber
        case .failed: AcornColor.rust
        }
    }
}

/// "Data" in the menu of a page.
struct PageDataMenu: View {
    var context: PageDataContext

    var body: some View {
        if !context.data.tables.isEmpty {
            Section("Data") {
                ForEach(context.data.liveTables) { t in
                    Menu(t.info.title) {
                        Button("Open Table", systemImage: "tablecells") { context.open(t) }
                        Button("Changes…", systemImage: "clock.arrow.circlepath") { context.sheet = .history(t) }
                        Button("Save as CSV", systemImage: "square.and.arrow.down") {
                            Task { await t.load(); context.saveCSV(t) }
                        }
                    }
                }
                ForEach(context.data.tables.filter(\.info.deleted)) { t in
                    Button("Bring Back “\(t.info.title)”", systemImage: "arrow.uturn.backward") { DataDeletedView.restore(t, context) }
                }
            }
        }
    }
}
