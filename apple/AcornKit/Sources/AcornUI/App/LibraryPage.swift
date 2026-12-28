import SwiftUI

public enum LibraryPage: String, CaseIterable, Sendable {
    case routines, meetings
    case tasks
    case files, pages, skills, usage

    var title: String { name.text }

    var name: LocalizedStringResource {
        switch self {
        case .routines: "Routines"
        case .meetings: "Meetings"
        case .tasks: "Tasks"
        case .files: "Files"
        case .pages: "Pages"
        case .skills: "Skills"
        case .usage: "Usage"
        }
    }

    var symbol: String {
        switch self {
        case .routines: "clock.arrow.circlepath"
        case .meetings: "person.wave.2.fill"
        case .tasks: "square.stack.3d.up.fill"
        case .files: "folder.fill"
        case .pages: "doc.richtext.fill"
        case .skills: "sparkles"
        case .usage: "chart.bar.fill"
        }
    }

    var tint: Color {
        switch self {
        case .routines, .pages: AcornColor.sky
        case .tasks, .files, .usage: AcornColor.accent
        case .skills: AcornColor.moss
        case .meetings: AcornColor.plum
        }
    }

    var feature: Feature? {
        switch self {
        case .routines: .routines
        case .meetings: .meetings
        case .tasks: .tasks
        case .pages: .pages
        case .skills: .skills
        case .files, .usage: nil
        }
    }

    func count(_ store: AcornStore) -> Int {
        switch self {
        case .tasks: store.openTasks.count
        case .meetings: store.meetings.now.count
        default: 0
        }
    }

    func news(_ store: AcornStore) -> String {
        let n = count(store)
        guard n > 0 else { return "" }
        return switch self {
        case .tasks: n == 1 ? String(localized: ", 1 open task") : String(localized: ", \(n) open tasks")
        case .meetings: n == 1 ? String(localized: ", 1 meeting now") : String(localized: ", \(n) meetings now")
        default: ""
        }
    }
}

extension [LibraryPage] {
    func count(_ store: AcornStore) -> Int { reduce(0) { $0 + $1.count(store) } }
    func news(_ store: AcornStore) -> String { map { $0.news(store) }.joined() }
}

struct LibraryPageView: View {
    var page: LibraryPage

    var body: some View {
        FeatureGate(page: page) {
            switch page {
            case .routines: RoutinesView()
            case .tasks: TasksView()
            case .meetings: MeetingsView()
            case .files: FilesView()
            case .pages: PagesLibraryView()
            case .skills: SkillsView()
            case .usage: UsageView()
            }
        }
    }
}
