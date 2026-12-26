import SwiftUI

/// A page of the Library, in the order they are shown. The raw value is the
/// name it is saved under.
public enum LibraryPage: String, CaseIterable, Sendable {
    case routines, meetings
    /// Background tasks of all bots.
    case tasks
    case files, pages, skills, usage

    var title: String { name.text }

    /// The title before it is translated. Its key is English in every language.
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

    /// The part of Acorn that can be turned off with this page.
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

    /// What goes on there now, for the number at its row.
    func count(_ store: AcornStore) -> Int {
        switch self {
        case .tasks: store.openTasks.count
        case .meetings: store.meetings.now.count
        default: 0
        }
    }
}

/// The page itself, or how to turn it on.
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
