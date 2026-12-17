
import 'package:flutter_riverpod/flutter_riverpod.dart';


class IdSetNotifier extends Notifier<Set<String>> {
  @override
  Set<String> build() => {};
  void add(Iterable<String> ids) => state = {...state, ...ids};
  void remove(Iterable<String> ids) => state = state.difference(ids.toSet());
}

class StringNotifier extends Notifier<String> {
  @override
  String build() => '';
  void set(String v) => state = v;
}
