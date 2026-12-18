import 'package:meowstro/models/models.dart';

final _manualName = RegExp(r'^[a-z0-9][a-z0-9-]{0,63}$');

/// The server's rule for manual names (no `.md`).
bool isValidManualName(String name) => _manualName.hasMatch(name);

/// Runs of entries with the same date, in the order given (the API sends newest first).
List<(String, List<LogEntry>)> groupByDay(List<LogEntry> entries) {
  final out = <(String, List<LogEntry>)>[];
  for (final e in entries) {
    if (out.isEmpty || out.last.$1 != e.date) out.add((e.date, []));
    out.last.$2.add(e);
  }
  return out;
}

const _weekdays = ['Mon', 'Tue', 'Wed', 'Thu', 'Fri', 'Sat', 'Sun'];
const _months = [
  'Jan',
  'Feb',
  'Mar',
  'Apr',
  'May',
  'Jun',
  'Jul',
  'Aug',
  'Sep',
  'Oct',
  'Nov',
  'Dec',
];

/// "Today", "Yesterday", or "Fri 18 Dec" (with the year when it is not this one) for a `YYYY-MM-DD` date.
String dayLabel(String date, DateTime now) {
  final d = DateTime.tryParse(date);
  if (d == null) return date;
  final diff = DateTime(
    now.year,
    now.month,
    now.day,
  ).difference(DateTime(d.year, d.month, d.day)).inDays;
  if (diff == 0) return 'Today';
  if (diff == 1) return 'Yesterday';
  return '${_weekdays[d.weekday - 1]} ${d.day} ${_months[d.month - 1]}${d.year == now.year ? '' : ' ${d.year}'}';
}

/// `HH:MM` in local time for a unix ms timestamp.
String clockTime(int ts) {
  final t = DateTime.fromMillisecondsSinceEpoch(ts);
  return '${t.hour.toString().padLeft(2, '0')}:${t.minute.toString().padLeft(2, '0')}';
}
