import 'package:material_ui/material_ui.dart';

import 'package:meowstro/state/mcp_server_logic.dart';
import 'package:meowstro/ui/common/widgets.dart';
import 'package:meowstro/ui/theme.dart';

/// Editable key/value rows (env or headers). The rows mutate [rows] in place; each row keeps its own controllers.
class KeyValueEditor extends StatefulWidget {
  final String title;
  final List<KeyValue> rows;
  final String keyHint, valueHint;
  const KeyValueEditor({super.key, required this.title, required this.rows, required this.keyHint, required this.valueHint});
  @override
  State<KeyValueEditor> createState() => _KeyValueEditorState();
}

class _KeyValueEditorState extends State<KeyValueEditor> {
  @override
  Widget build(BuildContext context) => Labeled(
    widget.title,
    Column(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        for (final r in widget.rows)
          Padding(
            key: ObjectKey(r),
            padding: const EdgeInsets.only(bottom: 6),
            child: _KeyValueRow(r, keyHint: widget.keyHint, valueHint: widget.valueHint, onRemove: () => setState(() => widget.rows.remove(r))),
          ),
        Align(
          alignment: Alignment.centerLeft,
          child: TextButton.icon(onPressed: () => setState(() => widget.rows.add(KeyValue())), icon: const Icon(Icons.add, size: 16), label: const Text('Add')),
        ),
      ],
    ),
  );
}

class _KeyValueRow extends StatefulWidget {
  final KeyValue row;
  final String keyHint, valueHint;
  final VoidCallback onRemove;
  const _KeyValueRow(this.row, {required this.keyHint, required this.valueHint, required this.onRemove});
  @override
  State<_KeyValueRow> createState() => _KeyValueRowState();
}

class _KeyValueRowState extends State<_KeyValueRow> {
  late final TextEditingController key = TextEditingController(text: widget.row.key);
  late final TextEditingController value = TextEditingController(text: widget.row.value);

  @override
  void dispose() {
    key.dispose();
    value.dispose();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) => Row(
    children: [
      Expanded(
        flex: 2,
        child: TextField(
          controller: key,
          style: mono,
          decoration: InputDecoration(hintText: widget.keyHint, isDense: true),
          onChanged: (v) => widget.row.key = v,
        ),
      ),
      const SizedBox(width: 8),
      Expanded(
        flex: 3,
        child: TextField(
          controller: value,
          style: mono,
          decoration: InputDecoration(hintText: widget.valueHint, isDense: true),
          onChanged: (v) => widget.row.value = v,
        ),
      ),
      TinyIcon(Icons.close, 'Remove', widget.onRemove),
    ],
  );
}
