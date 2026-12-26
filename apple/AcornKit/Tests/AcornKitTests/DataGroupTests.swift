import Foundation
import Testing
@testable import AcornKit

/// The numbers a page's charts and groups show.
@Suite("Groups and sums of a table")
struct DataGroupTests {
    static let stage = PageColumn(id: "stage", name: "Stage", type: .choice, options: [
        .init(id: "o1", name: "Open", color: "blue"), .init(id: "o2", name: "Won", color: "green"), .init(id: "o3", name: "Old", color: "red", deleted: true),
        .init(id: "o4", name: "Unused", color: "red", deleted: true),
    ])
    static let value = PageColumn(id: "value", name: "Value", type: .number, unit: "€")
    static let due = PageColumn(id: "due", name: "Due", type: .date)
    static let paid = PageColumn(id: "paid", name: "Paid", type: .checkbox)
    static let name = PageColumn(id: "name", name: "Name", type: .text)

    static func rows(_ cells: [PageCells]) -> [PageDataRow] {
        cells.enumerated().map { PageDataRow(id: "r\($0)", version: 1, cells: $1, position: Double($0)) }
    }

    // MARK: Sums

    @Test func choicesStandInTheirOwnOrder() {
        let rows = Self.rows([["stage": "o3", "value": 1], ["stage": "o2", "value": 10], ["stage": "o1", "value": 5], ["stage": "o2", "value": 2.5], ["value": 4], ["stage": "o1"]])
        let sums = DataSums(rows, x: Self.stage, y: Self.value).points
        #expect(sums.map(\.label) == ["Open", "Won", "Old", "Empty"])
        #expect(sums.map(\.value) == [5, 12.5, 1, 4], "a row without a value adds nothing")
        #expect(sums.map { $0.option?.id } == ["o1", "o2", "o3", nil])
        #expect(DataSums(rows, x: Self.stage, y: nil).points.map(\.value) == [2, 2, 1, 1], "without a column to add up, rows are counted")
        #expect(DataSums(Self.rows([["stage": "o1"], ["stage": "o2", "value": 1]]), x: Self.stage, y: Self.value).points.map(\.label) == ["Won"], "a choice without any value has no bar")
    }

    @Test func aCheckboxHasTwoBars() {
        let sums = DataSums(Self.rows([["paid": true], [:], ["paid": true]]), x: Self.paid, y: nil).points
        #expect(sums.map(\.label) == ["Yes", "No"] && sums.map(\.value) == [2, 1])
    }

    @Test func daysThenMonths() {
        let near = DataSums(Self.rows([["due": "2026-12-24T15:30"], ["due": "2026-12-22"], ["due": "2026-12-24"], [:]]), x: Self.due, y: nil)
        #expect(!near.monthly && near.points.map(\.id) == ["2026-12-22", "2026-12-24"] && near.points.map(\.value) == [1, 2], "a row without a day is on no day")
        let far = DataSums(Self.rows([["due": "2026-12-24"], ["due": "2026-02-01"], ["due": "2026-12-01"]]), x: Self.due, y: nil)
        #expect(far.monthly && far.points.map(\.id) == ["2026-02", "2026-12"] && far.points.map(\.value) == [1, 2])
        #expect(far.points.allSatisfy { $0.day != nil })
    }

    @Test func numbersAreInOrder() {
        #expect(DataSums(Self.rows([["value": 10], ["value": 9], ["value": 10]]), x: Self.value, y: nil).points.map(\.id) == ["9", "10"])
    }

    @Test func tooManyBarsEndInOthers() {
        let many = Self.rows((1...30).map { ["name": .string("n\($0)"), "value": .number(Double($0))] })
        let sums = DataSums(many, x: Self.name, y: Self.value).points
        #expect(sums.count == 24 && sums.last?.label == "Others" && sums.last?.isRest == true)
        #expect(sums.last?.value == 28, "1 to 7")
        #expect(sums.first?.label == "n8", "the largest stay in the order of the rows")
        #expect(sums.reduce(0) { $0 + $1.value } == 465, "no row is lost")
        #expect(DataSums(Array(many.prefix(24)), x: Self.name, y: Self.value).points.allSatisfy { !$0.isRest })
    }

    // MARK: Groups

    @Test func aBoardShowsEmptyColumnsAListDoesNot() {
        let rows = Self.rows([["stage": "o2"], ["stage": "o3"], [:]])
        let board = DataGroup.make(Self.stage, rows, showsEmpty: true)
        #expect(board.map(\.title) == ["Open", "Won", "Old", "No stage"], "a deleted choice only while rows have it")
        #expect(board.map(\.value) == ["o1", "o2", "o3", .null])
        #expect(DataGroup.make(Self.stage, rows, showsEmpty: false).map(\.title) == ["Won", "Old", "No stage"])
        #expect(DataGroup.make(Self.stage, Array(rows.prefix(1)), showsEmpty: true).map(\.title) == ["Open", "Won"])
    }

    @Test func theCountIsOfAllRows() {
        let rows = Self.rows([["name": "b"], ["name": "a"], ["name": "b"], ["name": "c"]])
        let groups = DataGroup.make(Self.name, Array(rows.prefix(2)), all: rows, showsEmpty: false)
        #expect(groups.map(\.title) == ["a", "b"] && groups.map(\.count) == [1, 2] && groups.map(\.rows.count) == [1, 1])
    }

    @Test func aCheckboxHasTwoGroups() {
        let groups = DataGroup.make(Self.paid, Self.rows([["paid": true], [:]]), showsEmpty: true)
        #expect(groups.map(\.title) == ["Not paid", "Paid"] && groups.map(\.value) == [.null, true] && groups.map(\.count) == [1, 1])
    }
}
