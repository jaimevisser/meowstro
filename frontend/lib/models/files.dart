import 'package:meowstro/models/json.dart';

/// One entry of `GET /projects/{id}/tree`.
class TreeEntry {
  final String name, path, type; // type: dir | file | symlink | submodule
  final int size;
  const TreeEntry(this.name, this.path, this.type, this.size);
  bool get isDir => type == 'dir';
  factory TreeEntry.fromJson(Json j) => TreeEntry('${j['name'] ?? ''}', '${j['path'] ?? ''}', '${j['type'] ?? 'file'}', (j['size'] as num?)?.toInt() ?? 0);
}

/// `GET /projects/{id}/file`.
class ProjectFile {
  final String path, content;
  final int size;
  final bool binary, truncated;
  const ProjectFile(this.path, this.content, this.size, this.binary, this.truncated);
  factory ProjectFile.fromJson(Json j) =>
      ProjectFile('${j['path'] ?? ''}', '${j['content'] ?? ''}', (j['size'] as num?)?.toInt() ?? 0, j['binary'] == true, j['truncated'] == true);
}
