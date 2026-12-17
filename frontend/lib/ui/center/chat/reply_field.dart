
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:material_ui/material_ui.dart';

import 'package:meowstro/models/models.dart';
import 'package:meowstro/state/connection.dart';
import 'package:meowstro/ui/common/widgets.dart';

class ReplyField extends ConsumerStatefulWidget {
  final FeedItem f;
  const ReplyField(this.f, {super.key});
  @override
  ConsumerState<ReplyField> createState() => _ReplyFieldState();
}

class _ReplyFieldState extends ConsumerState<ReplyField> {
  final _c = TextEditingController();
  @override
  void dispose() {
    _c.dispose();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) => Padding(
        padding: const EdgeInsets.only(bottom: 8),
        child: TextField(
          controller: _c,
          decoration: InputDecoration(hintText: 'Type an answer…', isDense: true, suffixIcon: IconButton(icon: const Icon(Icons.send, size: 16), onPressed: _send)),
          onSubmitted: (_) => _send(),
        ),
      );

  void _send() {
    final t = _c.text.trim();
    if (t.isEmpty) return;
    guarded(context, () => ref.read(apiProvider).answerFeed(widget.f.id, t));
  }
}
