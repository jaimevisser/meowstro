

/// Fraction (0..1) of the usage period that has passed, from the window name and its reset time; null if unknown.
double? periodElapsed(String window, int resetsAtMs) {
  if (resetsAtMs <= 0) return null;
  final reset = DateTime.fromMillisecondsSinceEpoch(resetsAtMs);
  final Duration len = switch (window) {
    '5h' => const Duration(hours: 5),
    'week' => const Duration(days: 7),
    'month' => reset.difference(DateTime(reset.year, reset.month - 1, reset.day, reset.hour, reset.minute)),
    _ => Duration.zero,
  };
  if (len == Duration.zero) return null;
  return (1 - reset.difference(DateTime.now()).inSeconds / len.inSeconds).clamp(0.0, 1.0);
}

/// Whether usage is running ahead of the period: the used share is above the share of the period that has passed.
/// False when the period's elapsed share is unknown.
bool burningFaster(double percent, double? elapsed) => elapsed != null && percent / 100 > elapsed;
