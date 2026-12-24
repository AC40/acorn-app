import AcornKit
import AVFoundation
import MediaPlayer
import SwiftUI

/// Plays the sound of a meeting from the server. One for the whole app: it
/// goes on while the user reads a chat, and on the iPhone with a locked screen.
@MainActor
@Observable
final class MeetingPlayer {
    private(set) var meetingId: String?
    private(set) var title = ""
    private(set) var isPlaying = false
    /// It wants to play and has no sound yet.
    private(set) var isLoading = false
    private(set) var time: Double = 0
    private(set) var duration: Double = 0
    /// The line that is spoken now.
    private(set) var line: String?
    var error: AcornError?
    @ObservationIgnored private var api: APIClient?
    /// The page of this meeting is on screen: it has its own controls.
    var pageOnScreen: String?
    private var placesTick = 0

    private(set) var rate: Double = {
        let r = UserDefaults.standard.double(forKey: MeetingPlayer.rateKey)
        return MeetingPlayer.rates.contains(r) ? r : 1
    }()

    static let rates: [Double] = [0.8, 1, 1.2, 1.5, 1.75, 2]
    static let step: Double = 15
    static let rateKey = "meetings.rate", placesKey = "meetings.places"

    /// Checks play without a sound: somebody may work at that Mac.
    @ObservationIgnored var isSilent = false
    @ObservationIgnored private var player: AVPlayer?
    @ObservationIgnored private var ticks: Any?
    @ObservationIgnored private var watch: [NSKeyValueObservation] = []
    @ObservationIgnored private var notes: [NSObjectProtocol] = []
    @ObservationIgnored private var lines: MeetingLines?
    /// A jump is under way: the clock shows its goal, not where the sound still is.
    @ObservationIgnored private var seeking = 0
    @ObservationIgnored private var remote: [(MPRemoteCommand, Any)] = []
    @ObservationIgnored private var savedAt = Date.distantPast

    // MARK: What a page shows

    func isOpen(_ id: String) -> Bool { meetingId == id }
    /// Where the user is in it: now, or when they last heard it.
    func place(_ m: Meeting) -> Double {
        _ = placesTick
        return meetingId == m.id ? time : Self.places()[m.id] ?? 0
    }

    /// The user looks at another moment: Play begins there.
    func setPlace(_ id: String, _ seconds: Double) {
        if meetingId == id, player != nil { seek(to: seconds); return }
        var all = Self.places()
        all[id] = seconds
        UserDefaults.standard.set(all, forKey: Self.placesKey)
        placesTick += 1
    }

    // MARK: Controls

    func toggle(_ m: Meeting, lines: MeetingLines, api: APIClient) {
        if meetingId == m.id, player != nil, error == nil {
            if isPlaying { pause() } else { resume() }
        } else {
            play(m, lines: lines, api: api, from: place(m))
        }
    }

    func play(_ m: Meeting, lines: MeetingLines, api: APIClient, from seconds: Double) {
        if meetingId != m.id || player == nil || error != nil { open(m, lines: lines, api: api) }
        // Near the end it starts again: nobody wants the last second.
        let total = max(duration, Double(m.durationMs) / 1000)
        seek(to: total > 0 && seconds > total - 2 ? 0 : seconds)
        resume()
    }

    func pause() {
        player?.pause()
        keepPlace()
    }

    func resume() {
        guard let player else { return }
        #if os(iOS)
        let session = AVAudioSession.sharedInstance()
        try? session.setCategory(.playback, mode: .spokenAudio)
        try? session.setActive(true)
        #endif
        if duration > 0, time >= duration - 0.3 { seek(to: 0) }
        player.defaultRate = Float(rate)
        player.play()
        tellSystem()
    }

    func skip(_ by: Double) { seek(to: time + by) }

    func seek(to seconds: Double) {
        guard let player else { return }
        let goal = max(0, duration > 0 ? min(seconds, duration) : seconds)
        seeking += 1
        time = goal
        follow()
        player.seek(to: CMTime(seconds: goal, preferredTimescale: 600), toleranceBefore: CMTime(value: 1, timescale: 10), toleranceAfter: CMTime(value: 1, timescale: 10)) { [weak self] _ in
            Task { @MainActor in
                guard let self else { return }
                self.seeking -= 1
                self.keepPlace()
                self.tellSystem()
            }
        }
    }

    func setRate(_ r: Double) {
        rate = r
        UserDefaults.standard.set(r, forKey: Self.rateKey)
        player?.defaultRate = Float(r)
        if isPlaying { player?.rate = Float(r) }
        tellSystem()
    }

    /// Ends it: another server, a deleted meeting, the user closed it.
    func stop() {
        guard meetingId != nil else { return }
        keepPlace()
        close()
        meetingId = nil
        title = ""
        for (command, token) in remote { command.removeTarget(token) }
        remote = []
        MPNowPlayingInfoCenter.default().nowPlayingInfo = nil
        #if os(iOS)
        try? AVAudioSession.sharedInstance().setActive(false, options: .notifyOthersOnDeactivation)
        #endif
    }

    // MARK: Opening

    private func open(_ m: Meeting, lines: MeetingLines, api: APIClient) {
        if meetingId != nil { keepPlace() }
        close()
        meetingId = m.id
        title = m.shownTitle
        duration = Double(m.durationMs) / 1000
        self.lines = lines
        self.api = api
        let request: URLRequest
        do { request = try api.meetingAudioRequest(m.id) } catch {
            self.error = AcornError.from(error)
            return
        }
        guard let url = request.url else { return }
        // The token goes with every request, also with those for a part (Range).
        var options: [String: Any] = ["AVURLAssetHTTPHeaderFieldsKey": request.allHTTPHeaderFields ?? [:]]
        // The address has no file name that says what it is.
        if let type = m.audio?.contentType, !type.isEmpty { options[AVURLAssetOverrideMIMETypeKey] = type }
        let item = AVPlayerItem(asset: AVURLAsset(url: url, options: options))
        item.audioTimePitchAlgorithm = .timeDomain
        let p = AVPlayer(playerItem: item)
        p.automaticallyWaitsToMinimizeStalling = true
        p.isMuted = isSilent
        player = p
        watch = [
            p.observe(\.timeControlStatus, options: [.new]) { [weak self] p, _ in
                let status = p.timeControlStatus
                Task { @MainActor in self?.statusChanged(status, of: p) }
            },
            item.observe(\.status, options: [.new]) { [weak self] item, _ in
                let status = item.status, seconds = item.duration.seconds, problem = item.error?.localizedDescription
                Task { @MainActor in self?.itemChanged(status, seconds: seconds, problem: problem, id: m.id) }
            },
        ]
        ticks = p.addPeriodicTimeObserver(forInterval: CMTime(value: 1, timescale: 5), queue: .main) { [weak self] t in
            MainActor.assumeIsolated { self?.tick(t.seconds) }
        }
        notes = [NotificationCenter.default.addObserver(forName: AVPlayerItem.didPlayToEndTimeNotification, object: item, queue: .main) { [weak self] _ in
            MainActor.assumeIsolated { self?.ended() }
        }]
        listen()
    }

    private func close() {
        if let ticks { player?.removeTimeObserver(ticks) }
        ticks = nil
        for n in notes { NotificationCenter.default.removeObserver(n) }
        notes = []
        watch = []
        player?.pause()
        player = nil
        lines = nil
        isPlaying = false
        isLoading = false
        seeking = 0
        time = 0
        duration = 0
        line = nil
        error = nil
    }

    private func statusChanged(_ s: AVPlayer.TimeControlStatus, of p: AVPlayer) {
        guard p === player else { return }
        isPlaying = s != .paused
        isLoading = s == .waitingToPlayAtSpecifiedRate
        tellSystem()
    }

    private func itemChanged(_ s: AVPlayerItem.Status, seconds: Double, problem: String?, id: String) {
        guard id == meetingId else { return }
        if s == .readyToPlay, seconds.isFinite, seconds > 0 {
            duration = seconds
            tellSystem()
        } else if s == .failed {
            isPlaying = false
            isLoading = false
            error = AcornError(code: "audio", message: "The sound could not be played.", hint: problem)
            // The system says little; the server knows why (the file is gone, no connection).
            Task { [weak self, api] in
                guard let why = await api?.meetingAudioProblem(id), let self, self.meetingId == id, self.error != nil else { return }
                self.error = why
            }
        }
    }

    private func tick(_ seconds: Double) {
        guard seeking == 0, seconds.isFinite, isPlaying else { return }
        time = seconds
        follow()
        if Date().timeIntervalSince(savedAt) > 5 { keepPlace() }
    }

    private func ended() {
        isPlaying = false
        time = duration
        keepPlace()
        tellSystem()
    }

    /// Tells the transcript which line is spoken; only when it changed.
    private func follow() {
        let now = lines.flatMap { l in MeetingLines.index(at: Int(time * 1000) + 150, in: l.segments).map { l.segments[$0].id } }
        if now != line { line = now }
    }

    // MARK: The place is kept

    private static func places() -> [String: Double] { UserDefaults.standard.dictionary(forKey: placesKey) as? [String: Double] ?? [:] }

    private func keepPlace() {
        guard let id = meetingId else { return }
        savedAt = Date()
        var all = Self.places()
        // Heard to the end: next time from the start.
        all[id] = time < 5 || (duration > 0 && time > duration - 5) ? nil : time
        if all.count > 100, let any = all.keys.first(where: { $0 != id }) { all[any] = nil }
        UserDefaults.standard.set(all, forKey: Self.placesKey)
    }

    // MARK: Lock screen, headphones, media keys

    private func listen() {
        guard remote.isEmpty else { return }
        let c = MPRemoteCommandCenter.shared()
        func on(_ command: MPRemoteCommand, _ act: @escaping @MainActor (MeetingPlayer) -> Void) {
            command.isEnabled = true
            remote.append((command, command.addTarget { @Sendable [weak self] _ in
                Task { @MainActor in if let self { act(self) } }
                return .success
            }))
        }
        on(c.playCommand) { $0.resume() }
        on(c.pauseCommand) { $0.pause() }
        on(c.togglePlayPauseCommand) { if $0.isPlaying { $0.pause() } else { $0.resume() } }
        c.skipForwardCommand.preferredIntervals = [NSNumber(value: Self.step)]
        c.skipBackwardCommand.preferredIntervals = [NSNumber(value: Self.step)]
        on(c.skipForwardCommand) { $0.skip(Self.step) }
        on(c.skipBackwardCommand) { $0.skip(-Self.step) }
        c.changePlaybackPositionCommand.isEnabled = true
        remote.append((c.changePlaybackPositionCommand, c.changePlaybackPositionCommand.addTarget { @Sendable [weak self] e in
            guard let to = (e as? MPChangePlaybackPositionCommandEvent)?.positionTime else { return .commandFailed }
            Task { @MainActor in self?.seek(to: to) }
            return .success
        }))
    }

    private func tellSystem() {
        guard meetingId != nil else { return }
        let info = MPNowPlayingInfoCenter.default()
        info.nowPlayingInfo = [
            MPMediaItemPropertyTitle: title,
            MPMediaItemPropertyArtist: "Acorn",
            MPMediaItemPropertyPlaybackDuration: duration,
            MPNowPlayingInfoPropertyElapsedPlaybackTime: time,
            MPNowPlayingInfoPropertyPlaybackRate: isPlaying ? rate : 0,
            MPNowPlayingInfoPropertyDefaultPlaybackRate: rate,
            MPNowPlayingInfoPropertyMediaType: MPNowPlayingInfoMediaType.audio.rawValue,
        ]
        #if os(macOS)
        info.playbackState = isPlaying ? .playing : .paused
        #endif
    }
}

// MARK: - The bar

/// Play, 15 seconds back and forward, the place, the speed.
struct PlayerBar: View {
    var meeting: Meeting
    var lines: MeetingLines
    /// The user moved: the transcript follows again.
    var onMove: () -> Void = {}
    @Environment(AcornStore.self) private var store
    @Environment(AppModel.self) private var app
    @State private var width: CGFloat = 600

    private var player: MeetingPlayer { app.meetingPlayer }
    private var total: Double { player.isOpen(meeting.id) && player.duration > 0 ? player.duration : Double(meeting.durationMs) / 1000 }

    var body: some View {
        let open = player.isOpen(meeting.id)
        VStack(spacing: 6) {
            if open, let error = player.error {
                ErrorMessageView(error, retry: { player.toggle(meeting, lines: lines, api: store.api) })
            }
            if width < 480 {
                VStack(spacing: 2) {
                    scrubber
                    HStack(spacing: 0) {
                        speed.frame(maxWidth: .infinity, alignment: .leading)
                        buttons
                        Color.clear.frame(maxWidth: .infinity, maxHeight: 1)
                    }
                }
            } else {
                HStack(spacing: 14) { buttons; scrubber; speed }
            }
        }
        .padding(.horizontal, 14).padding(.vertical, 8)
        // A bar over the page stays a bar, as those of the system do.
        .dynamicTypeSize(...DynamicTypeSize.accessibility1)
        .acornFloating(radius: Radius.xl)
        .onGeometryChange(for: CGFloat.self) { $0.size.width } action: { width = $0 }
        .accessibilityElement(children: .contain)
        .accessibilityLabel("Player")
    }

    private var buttons: some View {
        HStack(spacing: 6) {
            Button { move(-MeetingPlayer.step) } label: { Image(systemName: "gobackward.15").font(.system(size: 16, weight: .medium)) }
                .buttonStyle(.acornIcon(size: 34)).help("15 seconds back").accessibilityLabel("15 seconds back")
            Button {
                player.toggle(meeting, lines: lines, api: store.api)
                onMove()
            } label: {
                ZStack {
                    if player.isOpen(meeting.id), player.isLoading {
                        SpinnerRing(color: AcornColor.onAccent, size: 16).transition(.pop)
                    } else {
                        Image(systemName: player.isOpen(meeting.id) && player.isPlaying ? "pause.fill" : "play.fill")
                            .font(.system(size: 15, weight: .semibold)).foregroundStyle(AcornColor.onAccent)
                            .contentTransition(.symbolEffect(.replace))
                    }
                }
                .frame(width: 36, height: 36)
                .background(AcornColor.accent, in: Circle())
                .contentShape(Circle())
            }
            .buttonStyle(.plain)
            .accessibilityLabel(player.isOpen(meeting.id) && player.isPlaying ? "Pause" : "Play")
            .accessibilityIdentifier("meeting.play")
            Button { move(MeetingPlayer.step) } label: { Image(systemName: "goforward.15").font(.system(size: 16, weight: .medium)) }
                .buttonStyle(.acornIcon(size: 34)).help("15 seconds forward").accessibilityLabel("15 seconds forward")
        }
    }

    private var scrubber: some View {
        Scrubber(value: player.place(meeting), total: total, marks: meeting.notes.chapters.map { Double($0.atMs) / 1000 }) { to in
            jump(to)
        }
    }

    private var speed: some View {
        Menu {
            Picker("Speed", selection: Binding(get: { player.rate }, set: { player.setRate($0) })) {
                ForEach(MeetingPlayer.rates, id: \.self) { Text(Self.name($0)).tag($0) }
            }
            .pickerStyle(.inline)
        } label: {
            Text(Self.name(player.rate)).font(.acornCallout.weight(.semibold)).monospacedDigit().foregroundStyle(AcornColor.inkSecondary)
                .frame(minWidth: 44, minHeight: 32).contentShape(Rectangle())
        }
        .menuStyle(.button).buttonStyle(.plain).menuIndicator(.hidden).fixedSize()
        .help("Speed").accessibilityLabel("Speed").accessibilityValue(Self.name(player.rate))
    }

    static func name(_ r: Double) -> String { r.formatted(.number.precision(.fractionLength(0...2))) + "×" }

    private func move(_ by: Double) { jump(player.place(meeting) + by) }

    private func jump(_ to: Double) {
        if player.isOpen(meeting.id), player.error == nil { player.seek(to: to) } else { player.play(meeting, lines: lines, api: store.api, from: to) }
        onMove()
    }
}

/// The place in the sound: a thin line with a knob, chapters as small gaps.
struct Scrubber: View {
    var value: Double
    var total: Double
    var marks: [Double] = []
    var seek: (Double) -> Void
    @State private var held: Double?
    @State private var hovers = false

    var body: some View {
        let shown = held ?? min(value, total)
        HStack(spacing: 8) {
            Text(MeetingTime.clock(shown)).frame(minWidth: textScaled(38), alignment: .trailing)
            GeometryReader { g in
                let x = total > 0 ? g.size.width * shown / total : 0
                let high: CGFloat = held != nil || hovers ? 6 : 4
                ZStack(alignment: .leading) {
                    Capsule().fill(AcornColor.hairlineStrong).frame(height: high)
                    Capsule().fill(AcornColor.accent).frame(width: max(high, x), height: high)
                    ForEach(marks.filter { $0 > 1 && $0 < total }, id: \.self) { m in
                        Rectangle().fill(AcornColor.canvas).frame(width: 2, height: high).offset(x: g.size.width * m / total - 1)
                    }
                    Circle().fill(AcornColor.accent).frame(width: 12, height: 12).offset(x: x - 6)
                        .opacity(held != nil || hovers || PlatformTouch.isTouch ? 1 : 0)
                }
                .frame(maxHeight: .infinity)
                .contentShape(Rectangle())
                .gesture(DragGesture(minimumDistance: 0)
                    .onChanged { held = total * min(1, max(0, $0.location.x / max(1, g.size.width))) }
                    .onEnded { _ in
                        if let held { seek(held) }
                        held = nil
                    })
            }
            .frame(height: 28)
            .onHover { hovers = $0 }
            .animation(Motion.gentle(Motion.quick), value: held != nil || hovers)
            Text(MeetingTime.clock(total)).frame(minWidth: textScaled(38), alignment: .leading)
        }
        .font(.acornCaption).monospacedDigit().foregroundStyle(AcornColor.inkSecondary)
        .accessibilityElement(children: .ignore)
        .accessibilityLabel("Place in the sound")
        .accessibilityValue("\(MeetingTime.spoken(ms: Int(shown * 1000))) of \(MeetingTime.spoken(ms: Int(total * 1000)))")
        .accessibilityAdjustableAction { d in
            switch d {
            case .increment: seek(min(total, value + 15))
            case .decrement: seek(max(0, value - 15))
            @unknown default: break
            }
        }
    }
}

enum PlatformTouch {
    #if os(iOS)
    static let isTouch = true
    #else
    static let isTouch = false
    #endif
}

#if DEBUG
extension AppModel {
    /// Off-screen checks: works the player and says where it is.
    public func drivePlayer(_ what: String, to seconds: Double = 0) -> String {
        let p = meetingPlayer
        p.isSilent = true
        if let store, let id = p.pageOnScreen ?? p.meetingId, let m = store.meetings.meeting(id) {
            let lines = store.meetings.transcript(id)
            switch what {
            case "toggle": p.toggle(m, lines: lines, api: store.api)
            case "seek": p.play(m, lines: lines, api: store.api, from: seconds)
            case "stop": p.stop()
            default: break
            }
        }
        return "\(p.isPlaying ? "plays" : "rests")\(p.isLoading ? ", loading" : "") at \(p.time) of \(p.duration), line \(p.line ?? "-"), \(p.error?.message ?? "no problem")"
    }
}
#endif
