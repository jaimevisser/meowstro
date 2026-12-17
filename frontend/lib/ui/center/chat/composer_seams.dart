import 'dart:async';

import 'package:file_selector/file_selector.dart';
import 'package:flutter/services.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:material_ui/material_ui.dart';
import 'package:pasteboard/pasteboard.dart';


/// Reads the clipboard's image (png) or null. A seam: tests replace it, so they need no platform channel.
final clipboardImageProvider = Provider<Future<Uint8List?> Function()>((ref) => () => Pasteboard.image);

/// Opens the file dialog for images. A seam for tests.
final pickImagesProvider = Provider<Future<List<XFile>> Function()>((ref) => () => openFiles(acceptedTypeGroups: [composerImageTypes]));

/// The bar's buttons (attach, stop, send) are all 30 px, so the bar's height does not change when the stop button appears.
/// A plain IconButton keeps a 48 px tap target from the theme, which would overflow the bar.
Widget composerBarButton(Widget button) => SizedBox.square(dimension: 30, child: button);

const composerImageTypes = XTypeGroup(label: 'images', extensions: ['png', 'jpg', 'jpeg', 'gif', 'webp'], uniformTypeIdentifiers: ['public.image']);
