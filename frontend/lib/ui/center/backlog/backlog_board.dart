import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:material_ui/material_ui.dart';

import 'package:meowstro/models/models.dart';
import 'package:meowstro/state/backlog_logic.dart';
import 'package:meowstro/state/connection.dart';
import 'package:meowstro/state/providers.dart';
import 'package:meowstro/ui/center/backlog/backlog_detail.dart';
import 'package:meowstro/ui/center/backlog/backlog_row.dart';
import 'package:meowstro/ui/common/widgets.dart';
import 'package:meowstro/ui/theme.dart';

/// The backlog as a board: Investigate · Discuss · Do · In progress · Done. Open items are dragged (by their handle)
/// between the first three columns (changes the intent) and within a column (changes the order); a drop onto In progress
/// claims the item for its assigned cat. In progress and Done are owned by the claim and the work, so nothing leaves
/// them and nothing is dropped on Done. Every drop is one explicit request; nothing moves by itself.
class BacklogBoard extends ConsumerStatefulWidget {
  final Backlog backlog;
  final List<Agent> pvs;
  const BacklogBoard(this.backlog, this.pvs, {super.key});
  @override
  ConsumerState<BacklogBoard> createState() => _BoardState();
}

/// Where the dragged item would land: [card] null = the end of [col].
typedef _Marker = ({BoardColumn col, String? card, bool before});

class _BoardState extends ConsumerState<BacklogBoard> {
  Backlog get backlog => widget.backlog;
  List<Agent> get pvs => widget.pvs;
  final _marker = ValueNotifier<_Marker?>(null);

  @override
  void dispose() {
    _marker.dispose();
    super.dispose();
  }

  void _setMarker(_Marker? m) {
    if (_marker.value != m) _marker.value = m;
  }

  Future<void> _move(
    BuildContext context,
    WidgetRef ref,
    BacklogItem item,
    BoardColumn col, {
    String? before,
    String? after,
  }) async {
    final container = ProviderScope.containerOf(context);
    final messenger = ScaffoldMessenger.maybeOf(context);
    final api = ref.read(apiProvider);
    // only a change of column sets the intent (a `review` item stays `review` inside Do)
    final intent = columnOf(item) != col ? col.intent : null;
    try {
      await api.moveBacklogItem(
        item.id,
        before: before,
        after: after,
        intent: intent,
      );
    } catch (e) {
      toastOn(messenger, '$e', error: true);
    }
    container.invalidate(backlogProvider(item.projectId));
  }

  void _drop(
    BuildContext context,
    WidgetRef ref,
    BacklogItem item,
    BoardColumn col,
    List<BacklogItem> cards, {
    BacklogItem? onto,
    bool before = true,
  }) {
    _setMarker(null);
    if (col == BoardColumn.done) return;
    // a claimed card dropped on an open column is released and placed there (one request)
    if (!item.isOpen && !(item.isClaimed && col.isIntent)) return;
    if (col == BoardColumn.inProgress) {
      if (item.anyone) {
        toast(
          context,
          'Assign a cat first. Claiming needs a Purrvisor to take it.',
          warn: true,
        );
        return;
      }
      if (item.blocked) {
        toast(
          context,
          '${blockedLabel(item, backlog)}. Finish those first.',
          warn: true,
        );
        return;
      }
      final pv = pvs.where((a) => a.id == item.assigneeAgentId).firstOrNull;
      if (pv == null) {
        toast(
          context,
          'The Purrvisor this item is for is not available here.',
          warn: true,
        );
        return;
      }
      claimBacklog(context, ref, item, pv);
      return;
    }
    if (onto != null) {
      _move(
        context,
        ref,
        item,
        col,
        before: before ? onto.id : null,
        after: before ? null : onto.id,
      );
      return;
    }
    // dropped on the column itself: at its end
    final last = cards.where((c) => c.id != item.id).lastOrNull;
    if (last == null && columnOf(item) == col) return;
    _move(context, ref, item, col, after: last?.id);
  }

  @override
  Widget build(BuildContext context) {
    final cols = boardColumns(backlog);
    return LayoutBuilder(
      builder: (context, box) {
        // five columns fill a wide pane; a narrow one scrolls sideways instead of squeezing the cards
        final w = box.maxWidth.isFinite
            ? ((box.maxWidth - 4 * 10) / 5).clamp(250.0, 340.0)
            : 280.0;
        return SingleChildScrollView(
          key: const ValueKey('board-scroll'),
          scrollDirection: Axis.horizontal,
          child: Row(
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              for (final c in BoardColumn.values)
                Padding(
                  padding: EdgeInsets.only(
                    right: c == BoardColumn.done ? 0 : 10,
                  ),
                  child: SizedBox(
                    width: w,
                    child: _column(context, c, cols[c]!),
                  ),
                ),
            ],
          ),
        );
      },
    );
  }

  bool _accepts(BoardColumn col, BacklogItem d) =>
      col != BoardColumn.done && (d.isOpen || (d.isClaimed && col.isIntent));

  Widget _column(
    BuildContext context,
    BoardColumn col,
    List<BacklogItem> cards,
  ) {
    return DragTarget<BacklogItem>(
      key: ValueKey('column-${col.name}'),
      onWillAcceptWithDetails: (d) => _accepts(col, d.data),
      onMove: (_) => _setMarker((col: col, card: null, before: false)),
      onLeave: (_) => _setMarker(null),
      onAcceptWithDetails: (d) => _drop(context, ref, d.data, col, cards),
      builder: (context, hover, rejected) {
        final no = rejected.isNotEmpty; // an item is being dragged over a column it cannot go to
        return ValueListenableBuilder<_Marker?>(
          valueListenable: _marker,
          builder: (context, m, _) {
            final over = m?.col == col;
            return Container(
              key: ValueKey('column-box-${col.name}'),
              constraints: const BoxConstraints(minHeight: 120),
              padding: const EdgeInsets.fromLTRB(6, 6, 6, 10),
              decoration: BoxDecoration(
                color: no
                    ? C.bg
                    : over
                    ? C.accent.withValues(alpha: 0.10)
                    : C.panel2.withValues(alpha: 0.5),
                border: Border.all(
                  color: over ? C.accent : C.line,
                  width: over ? 2 : 1,
                ),
                borderRadius: BorderRadius.circular(10),
              ),
              child: Column(
                crossAxisAlignment: CrossAxisAlignment.start,
                children: [
                  Padding(
                    padding: const EdgeInsets.fromLTRB(4, 0, 0, 4),
                    child: Row(
                      children: [
                        Expanded(
                          child: Text(
                            '${col.label} · ${cards.length}',
                            key: ValueKey('column-title-${col.name}'),
                            style: const TextStyle(
                              color: C.dim,
                              fontSize: 12,
                              fontWeight: FontWeight.w600,
                            ),
                          ),
                        ),
                        if (col.isIntent)
                          TinyIcon(
                            Icons.add,
                            'New ${col.label} item',
                            () => showBacklogDetail(
                              context,
                              backlog: backlog,
                              pvs: pvs,
                              projectId: backlog.projectId,
                              intent: col.intent,
                            ),
                            size: 20,
                            key: ValueKey('add-${col.name}'),
                          ),
                      ],
                    ),
                  ),
                  if (no)
                    Padding(
                      padding: const EdgeInsets.all(6),
                      child: Text(
                        col == BoardColumn.done
                            ? 'Done follows the work: it cannot be dropped here'
                            : 'Only open items can be dropped here',
                        key: const ValueKey('column-no-drop'),
                        style: const TextStyle(color: C.dim, fontSize: 12),
                      ),
                    ),
                  if (cards.isEmpty && !no && !over)
                    const Padding(
                      padding: EdgeInsets.all(6),
                      child: Text(
                        'Nothing here',
                        style: TextStyle(color: C.dim, fontSize: 12),
                      ),
                    ),
                  for (final i in cards) _card(context, col, i, cards),
                  if (over && m!.card == null)
                    _line(const ValueKey('drop-marker')),
                ],
              ),
            );
          },
        );
      },
    );
  }

  /// The line that shows where the dragged item will land.
  Widget _line(Key key) => Container(
    key: key,
    height: 4,
    margin: const EdgeInsets.symmetric(vertical: 2),
    decoration: BoxDecoration(
      color: C.accent,
      borderRadius: BorderRadius.circular(2),
    ),
  );

  Widget _card(
    BuildContext context,
    BoardColumn col,
    BacklogItem i,
    List<BacklogItem> cards,
  ) {
    if (!i.isOpen && !i.isClaimed) return BacklogRow(i, backlog, pvs);
    final handle = Draggable<BacklogItem>(
      key: ValueKey('drag-${i.id}'),
      data: i,
      dragAnchorStrategy: pointerDragAnchorStrategy,
      feedback: Material(
        color: Colors.transparent,
        child: Container(
          width: 220,
          padding: const EdgeInsets.all(8),
          decoration: BoxDecoration(
            color: C.panel,
            border: Border.all(color: C.accent),
            borderRadius: BorderRadius.circular(8),
          ),
          child: Text(
            itemTitle(i),
            maxLines: 2,
            overflow: TextOverflow.ellipsis,
            style: const TextStyle(
              color: C.text,
              fontSize: 13,
              decoration: TextDecoration.none,
            ),
          ),
        ),
      ),
      child: MouseRegion(
        cursor: SystemMouseCursors.grab,
        child: Tooltip(
          message: i.isClaimed
              ? 'Drag to Do, Investigate or Discuss to release it'
              : 'Drag to another column, or to reorder',
          child: Container(
            width: 36,
            height: 36,
            margin: const EdgeInsets.only(left: 4),
            decoration: BoxDecoration(
              color: C.panel2,
              borderRadius: BorderRadius.circular(8),
            ),
            child: const Icon(Icons.drag_indicator, size: 26, color: C.dim),
          ),
        ),
      ),
    );
    final row = BacklogRow(i, backlog, pvs, handle: handle);
    if (!col.isIntent) return row;
    // dropping on a card puts the dragged item before it (upper half) or after it (lower half)
    final cardKey = GlobalKey();
    bool upperHalf(Offset global) {
      final box = cardKey.currentContext?.findRenderObject();
      return box is RenderBox
          ? box.globalToLocal(global).dy < box.size.height / 2
          : true;
    }

    return DragTarget<BacklogItem>(
      onWillAcceptWithDetails: (d) =>
          (d.data.isOpen || d.data.isClaimed) && d.data.id != i.id,
      onMove: (d) =>
          _setMarker((col: col, card: i.id, before: upperHalf(d.offset))),
      onLeave: (_) => _setMarker(null),
      onAcceptWithDetails: (d) => _drop(
        context,
        ref,
        d.data,
        col,
        cards,
        onto: i,
        before: upperHalf(d.offset),
      ),
      builder: (context, hover, _) => ValueListenableBuilder<_Marker?>(
        valueListenable: _marker,
        builder: (context, m, _) {
          final here = m != null && m.card == i.id;
          return Column(
            crossAxisAlignment: CrossAxisAlignment.stretch,
            children: [
              if (here && m.before)
                _line(ValueKey('drop-marker-before-${i.id}')),
              KeyedSubtree(key: cardKey, child: row),
              if (here && !m.before)
                _line(ValueKey('drop-marker-after-${i.id}')),
            ],
          );
        },
      ),
    );
  }
}
