import 'dart:convert';

import 'package:flutter_test/flutter_test.dart';
import 'package:meowstro/ui/center/tasks/task_view.dart';
import 'package:xterm/xterm.dart';

void main() {
  test('terminal output is written as it arrives, not on close', () {
    final term = Terminal();
    final feed = terminalFeed(term);
    feed.add(utf8.encode('jaime@mac % '));
    expect(term.buffer.lines[0].toString().trimRight(), 'jaime@mac %');
  });

  test('multi-byte characters split across chunks are not mangled', () {
    final term = Terminal();
    final feed = terminalFeed(term);
    final bytes = utf8.encode('café 🐱');
    feed.add(bytes.sublist(0, 4)); // ends inside the é
    feed.add(bytes.sublist(4));
    expect(term.buffer.lines[0].toString().trimRight(), 'café 🐱');
  });
}
