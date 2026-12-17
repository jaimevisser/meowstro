import 'package:meowstro/models/json.dart';

class SearchHit {
  final String kind, refId, title, snippet;
  const SearchHit(this.kind, this.refId, this.title, this.snippet);
  factory SearchHit.fromJson(Json j) => SearchHit(jStr(j['kind']), jStr(j['ref_id']), jStr(j['title']), jStr(j['snippet']));
}

class ProjectHit {
  final String path, text;
  final int line; // 0 for a file-name hit
  const ProjectHit(this.path, {this.line = 0, this.text = ''});
}

class ProjectSearchResult {
  final List<ProjectHit> results;
  final bool truncated;
  const ProjectSearchResult(this.results, this.truncated);
  factory ProjectSearchResult.fromJson(Json j) => ProjectSearchResult([
        for (final e in (j['results'] as List? ?? const []))
          if (e is Map) ProjectHit('${e['path'] ?? ''}', line: (e['line'] as num?)?.toInt() ?? 0, text: '${e['text'] ?? ''}')
      ], j['truncated'] == true);
}
