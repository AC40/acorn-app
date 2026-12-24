import Foundation

/// A call that goes on on this Mac.
public struct DetectedCall: Sendable, Equatable, Identifiable {
    /// The bundle id of the app; use it for `CallSound.app`.
    public var app: String
    /// "Zoom", "Google Chrome".
    public var name: String
    /// A call in a web page: the app does not tell which service it is.
    public var isBrowser: Bool
    public var id: String { app }

    public init(app: String, name: String, isBrowser: Bool) {
        self.app = app
        self.name = name
        self.isBrowser = isBrowser
    }
}

public enum CallEvent: Sendable, Equatable {
    case started(DetectedCall)
    case ended(DetectedCall)
}

/// Apps that make calls.
public enum CallApps {
    /// Bundle ids and the names people use.
    static let apps: [String: String] = [
        "us.zoom.xos": "Zoom",
        "com.microsoft.teams2": "Teams",
        "com.microsoft.teams": "Teams",
        "com.apple.FaceTime": "FaceTime",
        "com.apple.avconferenced": "FaceTime",
        "com.apple.mobilephone": "Phone",
        "com.tinyspeck.slackmacgap": "Slack",
        "com.hnc.Discord": "Discord",
        "com.hnc.DiscordPTB": "Discord",
        "com.hnc.DiscordCanary": "Discord",
        "Cisco-Systems.Spark": "Webex",
        "com.webex.meetingmanager": "Webex",
        "com.cisco.webexmeetingsapp": "Webex",
        "com.skype.skype": "Skype",
        "net.whatsapp.WhatsApp": "WhatsApp",
        "ru.keepcoder.Telegram": "Telegram",
        "org.telegram.desktop": "Telegram",
        "com.tdesktop.Telegram": "Telegram",
        "org.whispersystems.signal-desktop": "Signal",
        "com.viber.osx": "Viber",
        "com.logmein.GoToMeeting": "GoTo",
        "com.logmein.goto": "GoTo",
        "com.ringcentral.glip": "RingCentral",
        "com.ringcentral.ringcentralapp": "RingCentral",
        "com.google.meet": "Google Meet",
        "com.gather.Gather": "Gather",
        "com.pop.pop.app": "Pop",
        "co.tuple.app": "Tuple",
        "com.calcom.companion": "Cal.com",
        "im.riot.app": "Element",
        "org.jitsi.jitsi-meet": "Jitsi Meet",
        "com.nextcloud.talk.mac": "Nextcloud Talk",
        "com.dialpad.dialpad": "Dialpad",
        "com.whereby.app": "Whereby",
        "com.around.Around": "Around",
    ]

    static let browsers: Set<String> = [
        "com.apple.Safari", "com.apple.SafariTechnologyPreview",
        "com.google.Chrome", "com.google.Chrome.beta", "com.google.Chrome.dev", "com.google.Chrome.canary", "org.chromium.Chromium",
        "com.microsoft.edgemac", "com.microsoft.edgemac.Beta", "com.microsoft.edgemac.Dev",
        "org.mozilla.firefox", "org.mozilla.firefoxdeveloperedition", "org.mozilla.nightly", "app.zen-browser.zen", "io.gitlab.librewolf-community.librewolf",
        "company.thebrowser.Browser", "company.thebrowser.dia", "com.brave.Browser", "com.vivaldi.Vivaldi",
        "com.operasoftware.Opera", "com.operasoftware.OperaGX", "com.kagi.kagimacOS", "com.duckduckgo.macos.browser",
        "ai.perplexity.comet", "com.openai.atlas", "com.sigmaos.sigmaos.macos",
    ]

    /// Web pages that were installed as apps ("Google Meet" from Chrome or Safari).
    private static let pages = ["com.google.Chrome.app.", "com.microsoft.edgemac.app.", "com.brave.Browser.app.", "com.apple.Safari.WebApp.", "org.chromium.Chromium.app."]

    /// nil: an app that does not make calls (dictation, recorders, music, Acorn).
    public static func call(app: String, name: String) -> DetectedCall? {
        if let known = apps[app] { return DetectedCall(app: app, name: known, isBrowser: false) }
        if browsers.contains(app) || pages.contains(where: app.hasPrefix) { return DetectedCall(app: app, name: name, isBrowser: true) }
        return nil
    }
}

/// Decides from what apps do with sound when a call starts and ends.
struct CallDetector {
    struct App: Equatable {
        var app: String
        var name: String
        /// Uses the microphone.
        var input: Bool
        /// Plays sound.
        var output: Bool
    }

    /// A short use of the microphone is no call: a test in the settings, a
    /// voice message. Web pages also dictate and search by voice.
    static let appStart = 3.0
    static let browserStart = 8.0
    /// Changing the microphone or going to another room is no end.
    static let end = 6.0
    /// Some apps let the microphone go while the user is muted.
    static let muted = 90.0
    /// A web page that plays on (music in another tab) says nothing.
    static let browserMuted = 25.0

    private struct Watch {
        var call: DetectedCall
        var since: Double
        var told = false
        var noInput: Double?
        var nothing: Double?
    }
    private var watched: [String: Watch] = [:]

    /// The calls that go on now.
    var calls: [DetectedCall] { watched.values.filter(\.told).map(\.call).sorted { $0.app < $1.app } }

    /// `next`: look again at this time even when nothing changes; nil: no need.
    mutating func update(_ apps: [App], now: Double) -> (events: [CallEvent], next: Double?) {
        var events: [CallEvent] = []
        var next: Double?
        func again(_ t: Double) { next = min(next ?? .infinity, t) }
        var state: [String: (call: DetectedCall, input: Bool, output: Bool)] = [:]
        for a in apps {
            guard let c = CallApps.call(app: a.app, name: a.name) else { continue }
            let s = state[a.app]
            state[a.app] = (c, a.input || s?.input == true, a.output || s?.output == true)
        }
        for (id, s) in state where watched[id] == nil && s.input {
            watched[id] = Watch(call: s.call, since: now)
        }
        for (id, w) in watched {
            var w = w
            let s = state[id]
            let input = s?.input == true, output = s?.output == true
            if !w.told {
                if !input { watched[id] = nil; continue }
                let need = w.call.isBrowser ? Self.browserStart : Self.appStart
                if now - w.since >= need {
                    // A call also plays the others; a page that only listens dictates.
                    if output || !w.call.isBrowser { w.told = true; events.append(.started(w.call)) } else { again(now + 5) }
                } else { again(w.since + need) }
            } else if input {
                (w.noInput, w.nothing) = (nil, nil)
            } else {
                w.noInput = w.noInput ?? now
                w.nothing = output ? nil : (w.nothing ?? now)
                let ends = min(w.noInput! + (w.call.isBrowser ? Self.browserMuted : Self.muted), w.nothing.map { $0 + (s == nil ? 1 : Self.end) } ?? .infinity)
                if now >= ends { events.append(.ended(w.call)); watched[id] = nil; continue }
                again(ends)
            }
            watched[id] = w
        }
        return (events, next)
    }
}
