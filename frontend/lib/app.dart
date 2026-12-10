import 'package:material_ui/material_ui.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import 'state/connection.dart';
import 'ui/connect_screen.dart';
import 'ui/home.dart';
import 'ui/theme.dart';

class MeowstroApp extends ConsumerWidget {
  const MeowstroApp({super.key});
  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final conn = ref.watch(connectionProvider);
    return MaterialApp(
      title: 'Meowstro',
      debugShowCheckedModeBanner: false,
      theme: buildTheme(),
      home: conn.when(
        data: (_) => const Home(),
        loading: () => const ConnectScreen(busy: true),
        error: (e, _) => ConnectScreen(error: e),
      ),
    );
  }
}
