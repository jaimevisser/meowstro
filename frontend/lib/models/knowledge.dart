import 'package:meowstro/models/json.dart';

/// One line of a project's or the general log: `HH:MM > [Cat] text`, as the API returns it.
class LogEntry {
  final String id, date, cat, project, scope, text;
  final int ts;
  const LogEntry({
    required this.id,
    this.ts = 0,
    this.date = '',
    this.cat = '',
    this.project = '',
    this.scope = '',
    this.text = '',
  });
  factory LogEntry.fromJson(Json j) => LogEntry(
    id: jStr(j['id']),
    ts: jInt(j['ts']),
    date: jStr(j['date']),
    cat: jStr(j['cat']),
    project: jStr(j['project']),
    scope: jStr(j['scope']),
    text: jStr(j['text']),
  );
}

class LogPage {
  final List<LogEntry> entries;

  /// Cursor for the next (older) page; null on the last page.
  final String? next;
  const LogPage(this.entries, this.next);
}

/// Result of adding a note: [truncated] when the text was cut to 400 characters.
class LogWrite {
  final LogEntry entry;
  final bool truncated;
  const LogWrite(this.entry, this.truncated);
}

/// A row of the manuals list (no body).
class ManualSummary {
  final String name, description;
  final int updatedAt;
  const ManualSummary({
    required this.name,
    this.description = '',
    this.updatedAt = 0,
  });
  factory ManualSummary.fromJson(Json j) => ManualSummary(
    name: jStr(j['name']),
    description: jStr(j['description']),
    updatedAt: jInt(j['updated_at']),
  );
}

class Manual {
  final String name, description, body;
  final int updatedAt;
  const Manual({
    required this.name,
    this.description = '',
    this.body = '',
    this.updatedAt = 0,
  });
  factory Manual.fromJson(Json j) => Manual(
    name: jStr(j['name']),
    description: jStr(j['description']),
    body: jStr(j['body']),
    updatedAt: jInt(j['updated_at']),
  );
}
