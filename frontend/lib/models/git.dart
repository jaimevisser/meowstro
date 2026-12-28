import 'package:meowstro/models/json.dart';

class MergeResult {
  final bool merged, nothingToMerge;
  const MergeResult({this.merged = true, this.nothingToMerge = false});
  /// Tolerates older backends: `{merged: true}`, an empty body, or `{merged:false, nothing_to_merge:true}`.
  factory MergeResult.fromBody(dynamic r) {
    final m = r is Map ? r : const {};
    final nothing = m['nothing_to_merge'] == true;
    return MergeResult(merged: !nothing && m['merged'] != false, nothingToMerge: nothing);
  }
}

class FileChange {
  final String path, status;
  final int added, removed;
  const FileChange(this.path, this.status, this.added, this.removed);
  factory FileChange.fromJson(Json j) => FileChange(jStr(j['path']), jStr(j['status']), jInt(j['added']), jInt(j['removed']));
}

/// `GET /agents/{id}/changes`. [files] is the net list (what Merge/PR will produce). [uncommitted] and [committed] are the
/// two layers (a path may be in both, never in [files] only); `null` means an older backend that sends only `files`.
class ChangeSet {
  final List<FileChange> files;
  final List<FileChange>? uncommitted, committed;
  const ChangeSet({this.files = const [], this.uncommitted, this.committed});
  bool get hasGroups => uncommitted != null || committed != null;
  List<FileChange> get uncommittedFiles => uncommitted ?? const [];
  List<FileChange> get committedFiles => committed ?? const [];
  factory ChangeSet.fromJson(Json j) {
    List<FileChange>? list(String k) => j[k] is List ? (j[k] as List).whereType<Map>().map((e) => FileChange.fromJson(Map<String, dynamic>.from(e))).toList() : null;
    return ChangeSet(files: list('files') ?? const [], uncommitted: list('uncommitted'), committed: list('committed'));
  }
}

/// `GET /agents/{id}/diff`. Newer backends cap the text at 1 MiB: [truncated] says [unified] is cut, and [totalBytes] is the
/// full size when the backend sends it. Older backends send only `unified` (both are then absent: not truncated).
class DiffResult {
  final String unified;
  final bool truncated;
  final int? totalBytes;
  const DiffResult(this.unified, {this.truncated = false, this.totalBytes});
  factory DiffResult.fromJson(Json j) => DiffResult(
        j['unified']?.toString() ?? '',
        truncated: j['truncated'] == true,
        totalBytes: j['total_bytes'] is num ? (j['total_bytes'] as num).toInt() : null,
      );
}

class GithubRepo {
  final String name, url, description;
  const GithubRepo(this.name, this.url, this.description);
  /// The node lists repos as `owner/name` and clones GitHub projects from that same string, so it doubles as the URL.
  factory GithubRepo.fromJson(Json j) {
    final name = jStr(j['name'] ?? j['full_name'] ?? j['nameWithOwner']);
    final url = jStr(j['url'] ?? j['clone_url'] ?? j['html_url']);
    return GithubRepo(name, url.isEmpty ? name : url, jStr(j['description']));
  }
}

class GitRef {
  final String name, type; // type: branch | tag
  const GitRef(this.name, this.type);
}

class GitCommit {
  final String id, short, author, subject;
  final List<String> parents;
  final int time; // unix ms
  final List<GitRef> refs;
  const GitCommit(this.id, this.short, this.parents, this.author, this.time, this.subject, this.refs);
  factory GitCommit.fromJson(Json j) => GitCommit(
        '${j['id'] ?? ''}',
        '${j['short'] ?? ''}',
        [for (final p in (j['parents'] as List? ?? const [])) '$p'],
        '${j['author'] ?? ''}',
        (j['time'] as num?)?.toInt() ?? 0,
        '${j['subject'] ?? ''}',
        [for (final r in (j['refs'] as List? ?? const [])) if (r is Map) GitRef('${r['name'] ?? ''}', '${r['type'] ?? 'branch'}')],
      );
}

/// `GET /projects/{id}/git/graph`: commits newest first, parents always after their children.
class GitGraph {
  final String defaultBranch, head;
  final List<GitCommit> commits;
  const GitGraph(this.defaultBranch, this.head, this.commits);
  factory GitGraph.fromJson(Json j) => GitGraph('${j['default_branch'] ?? ''}', '${j['head'] ?? ''}',
      [for (final c in (j['commits'] as List? ?? const [])) if (c is Map) GitCommit.fromJson(Map<String, dynamic>.from(c))]);
}


class BranchInfo {
  final String name, sha;
  final int time;
  final bool isDefault;
  const BranchInfo(this.name, this.sha, this.time, this.isDefault);
}

/// `GET /projects/{id}/git/refs`: every branch (default first) and tag.
class GitRefs {
  final String defaultBranch, head;
  final List<BranchInfo> branches, tags;
  const GitRefs(this.defaultBranch, this.head, this.branches, this.tags);
  factory GitRefs.fromJson(Json j) {
    List<BranchInfo> l(dynamic d) => [
          for (final e in (d as List? ?? const []))
            if (e is Map) BranchInfo('${e['name'] ?? ''}', '${e['sha'] ?? ''}', (e['time'] as num?)?.toInt() ?? 0, e['default'] == true)
        ];
    return GitRefs('${j['default_branch'] ?? ''}', '${j['head'] ?? ''}', l(j['branches']), l(j['tags']));
  }
}

class CommitFile {
  final String path, status; // A | M | D | T
  final int added, removed;
  final bool binary;
  const CommitFile(this.path, this.status, this.added, this.removed, this.binary);
}

/// `GET /projects/{id}/git/commits/{sha}`.
class CommitDetail {
  final String id, short, author, subject, body;
  final List<String> parents;
  final int time;
  final List<CommitFile> files;
  const CommitDetail(this.id, this.short, this.parents, this.author, this.time, this.subject, this.body, this.files);
  factory CommitDetail.fromJson(Json j) => CommitDetail(
        '${j['id'] ?? ''}',
        '${j['short'] ?? ''}',
        [for (final p in (j['parents'] as List? ?? const [])) '$p'],
        '${j['author'] ?? ''}',
        (j['time'] as num?)?.toInt() ?? 0,
        '${j['subject'] ?? ''}',
        '${j['body'] ?? ''}',
        [
          for (final f in (j['files'] as List? ?? const []))
            if (f is Map) CommitFile('${f['path'] ?? ''}', '${f['status'] ?? 'M'}', (f['added'] as num?)?.toInt() ?? 0, (f['removed'] as num?)?.toInt() ?? 0, f['binary'] == true)
        ],
      );
}

class CommitDiff {
  final String path, unified;
  final bool truncated;
  const CommitDiff(this.path, this.unified, this.truncated);
  factory CommitDiff.fromJson(Json j) => CommitDiff('${j['path'] ?? ''}', '${j['unified'] ?? ''}', j['truncated'] == true);
}
