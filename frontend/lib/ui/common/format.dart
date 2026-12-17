


/// Compact token count: 512, 112k, 1.2M.
String formatTokens(int n) {
  if (n >= 1000000) {
    final m = (n / 1000000).toStringAsFixed(1);
    return '${m.endsWith('.0') ? m.substring(0, m.length - 2) : m}M';
  }
  if (n >= 1000) return '${(n / 1000).round()}k';
  return '$n';
}

/// AI credits of a Copilot turn to two decimals: 2.17.
String formatCredits(double n) => n.toStringAsFixed(2);
