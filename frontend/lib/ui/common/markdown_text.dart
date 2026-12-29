import 'package:flutter/services.dart';
import 'package:flutter_markdown_plus/flutter_markdown_plus.dart';
import 'package:material_ui/material_ui.dart';
import 'package:url_launcher/url_launcher.dart';

import 'package:meowstro/ui/theme.dart';

/// Opens a markdown link externally; only web and mail links, never file: or custom schemes.
Future<void> openMarkdownLink(String? href) async {
  final uri = href == null ? null : Uri.tryParse(href);
  if (uri == null || !const {'http', 'https', 'mailto'}.contains(uri.scheme)) return;
  await launchUrl(uri, mode: LaunchMode.externalApplication);
}

/// Markdown in the app theme: selectable, links open externally, fenced code is monospace, scrollable and copyable.
/// Safe on partial input, so streaming messages can be passed as they grow.
class MarkdownText extends StatelessWidget {
  final String data;
  final double fontSize;
  /// false when a `SelectionArea` above owns selection (see `QueueableSelection`).
  final bool selectable;
  const MarkdownText(this.data, {super.key, this.fontSize = 14, this.selectable = true});

  @override
  Widget build(BuildContext context) {
    final base = TextStyle(color: C.text, fontSize: fontSize, height: 1.45);
    final code = mono.copyWith(fontSize: fontSize - 1.5, backgroundColor: C.code);
    return MarkdownBody(
      data: data,
      selectable: selectable,
      softLineBreak: true,
      onTapLink: (_, href, _) => openMarkdownLink(href),
      builders: {'pre': _CodeBlockBuilder(code, selectable: selectable)},
      styleSheet: MarkdownStyleSheet(
        p: base,
        pPadding: EdgeInsets.zero,
        a: base.copyWith(color: C.accent, decoration: TextDecoration.underline),
        strong: base.copyWith(fontWeight: FontWeight.w700),
        em: base.copyWith(fontStyle: FontStyle.italic),
        del: base.copyWith(decoration: TextDecoration.lineThrough, color: C.dim),
        h1: base.copyWith(fontSize: fontSize + 6, fontWeight: FontWeight.w700),
        h2: base.copyWith(fontSize: fontSize + 4, fontWeight: FontWeight.w700),
        h3: base.copyWith(fontSize: fontSize + 2, fontWeight: FontWeight.w700),
        h4: base.copyWith(fontWeight: FontWeight.w700),
        h5: base.copyWith(fontWeight: FontWeight.w700),
        h6: base.copyWith(fontWeight: FontWeight.w700, color: C.dim),
        code: code,
        codeblockPadding: const EdgeInsets.all(10),
        codeblockDecoration: BoxDecoration(color: C.code, border: Border.all(color: C.line), borderRadius: BorderRadius.circular(8)),
        blockquote: base.copyWith(color: C.dim),
        blockquoteDecoration: const BoxDecoration(border: Border(left: BorderSide(color: C.line, width: 3))),
        blockquotePadding: const EdgeInsets.only(left: 10),
        listBullet: base,
        tableHead: base.copyWith(fontWeight: FontWeight.w700),
        tableBody: base,
        tableBorder: TableBorder.all(color: C.line),
        tableCellsPadding: const EdgeInsets.symmetric(horizontal: 8, vertical: 4),
        horizontalRuleDecoration: const BoxDecoration(border: Border(top: BorderSide(color: C.line))),
        blockSpacing: 8,
      ),
    );
  }
}

/// Fenced code: horizontally scrollable monospace with a copy button.
class _CodeBlockBuilder extends MarkdownElementBuilder {
  final TextStyle style;
  final bool selectable;
  _CodeBlockBuilder(this.style, {this.selectable = true});

  @override
  bool isBlockElement() => true;

  @override
  Widget? visitElementAfterWithContext(BuildContext context, element, TextStyle? preferredStyle, TextStyle? parentStyle) {
    final text = element.textContent.trimRight();
    return Container(
      width: double.infinity,
      decoration: BoxDecoration(color: C.code, border: Border.all(color: C.line), borderRadius: BorderRadius.circular(8)),
      child: Stack(children: [
        SingleChildScrollView(
          scrollDirection: Axis.horizontal,
          padding: const EdgeInsets.fromLTRB(10, 10, 34, 10),
          child: selectable ? SelectableText(text, style: style.copyWith(backgroundColor: Colors.transparent)) : Text(text, style: style.copyWith(backgroundColor: Colors.transparent)),
        ),
        Positioned(
          top: 0,
          right: 0,
          child: IconButton(
            tooltip: 'Copy',
            visualDensity: VisualDensity.compact,
            iconSize: 14,
            color: C.dim,
            icon: const Icon(Icons.copy),
            onPressed: () => Clipboard.setData(ClipboardData(text: text)),
          ),
        ),
      ]),
    );
  }
}
