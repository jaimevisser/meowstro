import 'dart:async';

import 'package:flutter_riverpod/flutter_riverpod.dart';

import 'package:meowstro/models/models.dart';
import 'package:meowstro/state/connection.dart';
import 'package:meowstro/state/notifiers.dart';

// ---- search ------------------------------------------------------------

final searchQueryProvider = NotifierProvider<StringNotifier, String>(StringNotifier.new);

final searchResultsProvider = FutureProvider<List<SearchHit>>((ref) async {
  final q = ref.watch(searchQueryProvider).trim();
  if (q.isEmpty) return const [];
  await Future<void>.delayed(const Duration(milliseconds: 250)); // debounce (provider is re-created on change)
  if (ref.read(searchQueryProvider).trim() != q) return const [];
  return ref.read(apiProvider).search(q);
});
