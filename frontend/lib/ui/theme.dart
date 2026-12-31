import 'package:material_ui/material_ui.dart';

class C {
  static const bg = Color(0xFF14161A);
  static const panel = Color(0xFF1B1E24);
  static const panel2 = Color(0xFF22262E);
  static const line = Color(0xFF2D323C);
  static const text = Color(0xFFE6E8EC);
  static const dim = Color(0xFF8B93A1);
  static const accent = Color(0xFFFF9F43);
  static const ok = Color(0xFF4AC98A);
  static const warn = Color(0xFFF2C14E);
  static const bad = Color(0xFFEF6B6B);
  static const blue = Color(0xFF3B82F6);
  /// A Purrvisor whose kittens are busy (lowest-priority dot colour).
  static const pink = Color(0xFFF472B6);
  static const code = Color(0xFF101216);
}

const mono = TextStyle(fontFamily: 'Menlo', fontFamilyFallback: ['Consolas', 'monospace'], fontSize: 12, color: C.text);

ThemeData buildTheme() {
  final base = ThemeData.dark(useMaterial3: true);
  return base.copyWith(
    scaffoldBackgroundColor: C.bg,
    colorScheme: const ColorScheme.dark(primary: C.accent, secondary: C.accent, surface: C.panel, error: C.bad, onPrimary: Colors.black),
    dividerColor: C.line,
    canvasColor: C.panel,
    cardColor: C.panel2,
    textTheme: base.textTheme.apply(bodyColor: C.text, displayColor: C.text).copyWith(
          bodyMedium: const TextStyle(fontSize: 13, color: C.text),
        ),
    inputDecorationTheme: InputDecorationTheme(
      isDense: true,
      filled: true,
      fillColor: C.panel2,
      contentPadding: const EdgeInsets.symmetric(horizontal: 10, vertical: 9),
      border: OutlineInputBorder(borderRadius: BorderRadius.circular(8), borderSide: const BorderSide(color: C.line)),
      enabledBorder: OutlineInputBorder(borderRadius: BorderRadius.circular(8), borderSide: const BorderSide(color: C.line)),
      focusedBorder: OutlineInputBorder(borderRadius: BorderRadius.circular(8), borderSide: const BorderSide(color: C.accent)),
    ),
    filledButtonTheme: FilledButtonThemeData(
        style: FilledButton.styleFrom(backgroundColor: C.accent, foregroundColor: Colors.black, shape: RoundedRectangleBorder(borderRadius: BorderRadius.circular(7)))),
    outlinedButtonTheme: OutlinedButtonThemeData(
        style: OutlinedButton.styleFrom(foregroundColor: C.text, side: const BorderSide(color: C.line), shape: RoundedRectangleBorder(borderRadius: BorderRadius.circular(7)))),
    dialogTheme: const DialogThemeData(backgroundColor: C.panel),
    popupMenuTheme: const PopupMenuThemeData(color: C.panel2),
    dividerTheme: const DividerThemeData(color: C.line, space: 1, thickness: 1),
  );
}
