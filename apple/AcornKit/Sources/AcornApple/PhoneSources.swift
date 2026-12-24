#if os(iOS)
import CoreLocation
import Foundation
@preconcurrency import HealthKit
import MapKit

/// Where the iPhone is, asked once per request.
@MainActor
public final class PhoneLocation: NSObject, LocationSource, CLLocationManagerDelegate {
    private let manager = CLLocationManager()
    private var waiting: [CheckedContinuation<CLLocation, any Error>] = []

    public override init() {
        super.init()
        manager.delegate = self
        manager.desiredAccuracy = kCLLocationAccuracyHundredMeters
    }

    public func current() async throws -> Place {
        let spot: CLLocation = try await withCheckedThrowingContinuation { c in
            waiting.append(c)
            if waiting.count == 1 { manager.requestLocation() }
        }
        var p = Place(latitude: spot.coordinate.latitude, longitude: spot.coordinate.longitude, accuracyMeters: spot.horizontalAccuracy.rounded(), at: spot.timestamp,
                      rough: manager.accuracyAuthorization == .reducedAccuracy)
        // The address is nice to have: do not wait long for it.
        if let request = MKReverseGeocodingRequest(location: spot) {
            let limit = Task {
                try await Task.sleep(for: .seconds(4))
                request.cancel()
            }
            let item = try? await request.mapItems.first
            limit.cancel()
            p.place = item?.address?.fullAddress.replacingOccurrences(of: "\n", with: ", ") ?? ""
        }
        return p
    }

    private func finish(_ r: Result<CLLocation, any Error>) {
        for c in waiting { c.resume(with: r) }
        waiting = []
    }

    public nonisolated func locationManager(_ manager: CLLocationManager, didUpdateLocations locations: [CLLocation]) {
        guard let last = locations.last else { return }
        MainActor.assumeIsolated { finish(.success(last)) }
    }

    public nonisolated func locationManager(_ manager: CLLocationManager, didFailWithError error: any Error) {
        let denied = (error as? CLError)?.code == .denied
        MainActor.assumeIsolated {
            finish(.failure(denied ? AppleDataError(.permissionDenied) : AppleDataError(.failed, "The iPhone could not find its position. It may be indoors or Location Services may be off. Try again later or ask the user where they are.")))
        }
    }
}

/// Daily values from Health. Read only.
public struct PhoneHealth: HealthSource {
    let store = HKHealthStore()
    public init() {}

    private struct Metric { var type: HKQuantityTypeIdentifier; var unit: HKUnit; var options: HKStatisticsOptions; var digits: Double = 0 }
    private static let quantities: [String: Metric] = [
        "steps": Metric(type: .stepCount, unit: .count(), options: .cumulativeSum),
        "distance_km": Metric(type: .distanceWalkingRunning, unit: .meterUnit(with: .kilo), options: .cumulativeSum, digits: 2),
        "flights": Metric(type: .flightsClimbed, unit: .count(), options: .cumulativeSum),
        "active_kcal": Metric(type: .activeEnergyBurned, unit: .kilocalorie(), options: .cumulativeSum),
        "exercise_min": Metric(type: .appleExerciseTime, unit: .minute(), options: .cumulativeSum),
        "resting_heart_rate": Metric(type: .restingHeartRate, unit: .count().unitDivided(by: .minute()), options: .discreteAverage),
        "heart_rate": Metric(type: .heartRate, unit: .count().unitDivided(by: .minute()), options: .discreteAverage),
        "heart_rate_variability_ms": Metric(type: .heartRateVariabilitySDNN, unit: .secondUnit(with: .milli), options: .discreteAverage),
        "weight_kg": Metric(type: .bodyMass, unit: .gramUnit(with: .kilo), options: .discreteAverage, digits: 1),
    ]

    public static var readTypes: Set<HKObjectType> {
        Set(quantities.values.map { HKQuantityType($0.type) as HKObjectType } + [HKCategoryType(.sleepAnalysis), HKCategoryType(.appleStandHour), HKObjectType.workoutType()])
    }

    public func read(_ metrics: [String], from: Day, to: Day, zone: TimeZone) async throws -> HealthDays {
        let cal = Day.calendar(zone), start = from.start(in: zone)
        guard let end = cal.date(byAdding: .day, value: 1, to: to.start(in: zone)) else { throw AppleDataError(.invalid, "The days are not valid.") }
        var values: [String: [String: Double]] = [:]
        for (name, m) in Self.quantities where metrics.contains(name) {
            for (day, v) in try await daily(m, start, end, cal) {
                let p = pow(10, m.digits)
                values[day, default: [:]][name] = (v * p).rounded() / p
            }
        }
        if metrics.contains("sleep_hours") {
            for (day, hours) in try await sleep(start, end, cal) where hours > 0 { values[day, default: [:]]["sleep_hours"] = (hours * 10).rounded() / 10 }
        }
        if metrics.contains("stand_hours") {
            for s in try await samples(HKCategoryType(.appleStandHour), start, end) where s.value == HKCategoryValueAppleStandHour.stood.rawValue {
                values[Day(s.startDate, in: zone).description, default: [:]]["stand_hours", default: 0] += 1
            }
        }
        var days: [HealthDays.DayValues] = [], at = start
        while at < end {
            let name = Day(at, in: zone).description
            days.append(.init(day: name, values: values[name] ?? [:]))
            guard let next = cal.date(byAdding: .day, value: 1, to: at) else { break }
            at = next
        }
        return HealthDays(days: days, workouts: metrics.contains("workouts") ? try await workouts(start, end) : [])
    }

    private func daily(_ m: Metric, _ start: Date, _ end: Date, _ cal: Calendar) async throws -> [(String, Double)] {
        let q = HKStatisticsCollectionQueryDescriptor(
            predicate: .quantitySample(type: HKQuantityType(m.type), predicate: HKQuery.predicateForSamples(withStart: start, end: end)),
            options: m.options, anchorDate: start, intervalComponents: DateComponents(day: 1))
        let result = try await Self.translate { try await q.result(for: store) }
        var out: [(String, Double)] = []
        result.enumerateStatistics(from: start, to: end) { s, _ in
            let v = m.options == .cumulativeSum ? s.sumQuantity() : s.averageQuantity()
            if let v, s.startDate < end { out.append((Day(s.startDate, in: cal.timeZone).description, v.doubleValue(for: m.unit))) }
        }
        return out
    }

    private func samples(_ type: HKCategoryType, _ start: Date, _ end: Date) async throws -> [HKCategorySample] {
        let q = HKSampleQueryDescriptor(predicates: [.categorySample(type: type, predicate: HKQuery.predicateForSamples(withStart: start, end: end))], sortDescriptors: [SortDescriptor(\.startDate)])
        return try await Self.translate { try await q.result(for: store) }
    }

    /// A night counts for the day it ends on. Watch and iPhone both record
    /// it, so times that overlap count once.
    private func sleep(_ start: Date, _ end: Date, _ cal: Calendar) async throws -> [String: Double] {
        let asleep = Set(HKCategoryValueSleepAnalysis.allAsleepValues.map(\.rawValue))
        let all = try await samples(HKCategoryType(.sleepAnalysis), start.addingTimeInterval(-43200), end).filter { asleep.contains($0.value) }
        return SleepNights.hours(all.map { ($0.startDate, $0.endDate) }, from: start, to: end, zone: cal.timeZone)
    }

    private func workouts(_ start: Date, _ end: Date) async throws -> [HealthDays.Workout] {
        let q = HKSampleQueryDescriptor(predicates: [.workout(HKQuery.predicateForSamples(withStart: start, end: end))], sortDescriptors: [SortDescriptor(\.startDate)], limit: 200)
        return try await Self.translate { try await q.result(for: store) }.map { w in
            func sum(_ t: HKQuantityTypeIdentifier, _ u: HKUnit) -> Double { w.statistics(for: HKQuantityType(t))?.sumQuantity()?.doubleValue(for: u) ?? 0 }
            let distance = sum(.distanceWalkingRunning, .meterUnit(with: .kilo)) + sum(.distanceCycling, .meterUnit(with: .kilo)) + sum(.distanceSwimming, .meterUnit(with: .kilo))
            return .init(type: Self.name(w.workoutActivityType), start: w.startDate, minutes: (w.duration / 60).rounded(), kcal: sum(.activeEnergyBurned, .kilocalorie()).rounded(), distanceKm: (distance * 100).rounded() / 100)
        }
    }

    private static func name(_ t: HKWorkoutActivityType) -> String {
        switch t {
        case .running: "running"
        case .walking: "walking"
        case .cycling: "cycling"
        case .swimming: "swimming"
        case .hiking: "hiking"
        case .yoga: "yoga"
        case .traditionalStrengthTraining, .functionalStrengthTraining: "strength training"
        case .highIntensityIntervalTraining: "interval training"
        case .rowing: "rowing"
        case .elliptical: "elliptical"
        case .soccer: "soccer"
        case .tennis: "tennis"
        case .climbing: "climbing"
        case .downhillSkiing: "skiing"
        case .pilates: "pilates"
        case .cardioDance, .socialDance: "dance"
        default: "other"
        }
    }

    private static func translate<T>(_ body: () async throws -> T) async throws -> T {
        do { return try await body() } catch let e as HKError {
            switch e.code {
            case .errorDatabaseInaccessible: throw AppleDataError(.failed, "Health data is locked while the iPhone is locked. Ask the user to unlock it.")
            case .errorAuthorizationDenied, .errorAuthorizationNotDetermined: throw AppleDataError(.permissionDenied)
            case .errorNoData: throw AppleDataError(.failed, "Health has no data for this.")
            default: throw e
            }
        }
    }
}
#endif
