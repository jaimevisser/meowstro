import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:material_ui/material_ui.dart';

import 'package:meowstro/api/api_client.dart';
import 'package:meowstro/models/models.dart';
import 'package:meowstro/state/api_providers.dart';
import 'package:meowstro/state/knowledge.dart';
import 'package:meowstro/state/knowledge_logic.dart';
import 'package:meowstro/ui/center/knowledge/log_row.dart';
import 'package:meowstro/ui/common/toast.dart';
import 'package:meowstro/ui/theme.dart';

/// The paged, day-grouped log for one [query]. Older pages load as the list nears its end, or from the button at the end.
class LogList extends ConsumerStatefulWidget {
  final LogQuery query;
  final bool showLabels;
  final String emptyText;
  const LogList(
    this.query, {
    super.key,
    this.showLabels = false,
    required this.emptyText,
  });

  @override
  ConsumerState<LogList> createState() => _LogListState();
}

class _LogListState extends ConsumerState<LogList> {
  final _scroll = ScrollController();

  @override
  void initState() {
    super.initState();
    _scroll.addListener(() {
      if (_scroll.hasClients && _scroll.position.extentAfter < 300) _more();
    });
  }

  @override
  void dispose() {
    _scroll.dispose();
    super.dispose();
  }

  Future<void> _more() async {
    try {
      await ref.read(logFeedProvider(widget.query).notifier).loadMore();
    } catch (e) {
      if (mounted) toast(context, apiErrorText(e), error: true);
    }
  }

  @override
  Widget build(BuildContext context) {
    final feed = ref.watch(logFeedProvider(widget.query));
    final projects = ref.watch(projectsProvider).value ?? const <Project>[];
    final names = {for (final p in projects) p.id: p.name};
    return feed.when(
      loading: () => const Center(child: CircularProgressIndicator()),
      error: (e, _) => Center(
        child: Text(apiErrorText(e), style: const TextStyle(color: C.warn)),
      ),
      data: (s) {
        if (s.entries.isEmpty) {
          return Center(
            child: Padding(
              padding: const EdgeInsets.all(24),
              child: Text(
                widget.emptyText,
                textAlign: TextAlign.center,
                style: const TextStyle(color: C.dim, height: 1.5),
              ),
            ),
          );
        }
        final now = DateTime.now();
        return CustomScrollView(
          controller: _scroll,
          slivers: [
            for (final (date, entries) in groupByDay(s.entries)) ...[
              SliverPersistentHeader(
                pinned: true,
                delegate: DayHeaderDelegate(dayLabel(date, now)),
              ),
              SliverList.builder(
                itemCount: entries.length,
                itemBuilder: (_, i) {
                  final e = entries[i];
                  final label = widget.showLabels
                      ? (e.scope == 'general' || e.project.isEmpty
                            ? 'General'
                            : names[e.project] ?? 'Removed project')
                      : null;
                  return LogRow(e, label: label);
                },
              ),
            ],
            SliverToBoxAdapter(
              child: Padding(
                padding: const EdgeInsets.symmetric(vertical: 12),
                child: Center(
                  child: s.loadingMore
                      ? const SizedBox(
                          width: 18,
                          height: 18,
                          child: CircularProgressIndicator(strokeWidth: 2),
                        )
                      : s.next != null
                      ? TextButton(
                          onPressed: _more,
                          child: const Text('Load older'),
                        )
                      : const Text(
                          'Start of the log',
                          style: TextStyle(color: C.dim, fontSize: 12),
                        ),
                ),
              ),
            ),
          ],
        );
      },
    );
  }
}
