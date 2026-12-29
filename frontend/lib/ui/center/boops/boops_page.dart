import 'package:material_ui/material_ui.dart';
import 'package:meowstro/api/api_client.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import 'package:meowstro/ui/common/agent_cat.dart';
import 'package:meowstro/models/models.dart';
import 'package:meowstro/state/connection.dart';
import 'package:meowstro/state/providers.dart';
import 'package:meowstro/state/replica_logic.dart';
import 'package:meowstro/ui/common/widgets.dart';
import 'package:meowstro/ui/theme.dart';

/// Boops: automations that activate a cat. Sources: a schedule, or each time the node starts.
class BoopsPage extends ConsumerStatefulWidget {
  const BoopsPage({super.key});

  @override
  ConsumerState<BoopsPage> createState() => _BoopsPageState();
}

class _BoopsPageState extends ConsumerState<BoopsPage> {
  @override
  void initState() {
    super.initState();
    // opening the tab shows the current list, even if events were missed; a first open already fetches
    WidgetsBinding.instance.addPostFrameCallback((_) {
      if (mounted && ref.read(boopsProvider).hasValue) ref.invalidate(boopsProvider);
    });
  }

  @override
  Widget build(BuildContext context) {
    final boops = ref.watch(boopsProvider).value ?? const <Boop>[];
    return PageFrame(
      title: 'Boops',
      actions: [FilledButton.icon(onPressed: () => showBoopDialog(context, ref), icon: const Icon(Icons.add, size: 16), label: const Text('New boop'))],
      child: boops.isEmpty
          ? const Center(
              child: Padding(
                padding: EdgeInsets.all(24),
                child: Text('No boops yet.\nA boop wakes a cat at a set time with a message, like a daily stand-up or a weekly dependency check.', textAlign: TextAlign.center, style: TextStyle(color: C.dim, height: 1.5)),
              ),
            )
          : ListView(padding: const EdgeInsets.all(16), children: [
              Center(
                child: ConstrainedBox(constraints: const BoxConstraints(maxWidth: 760), child: Column(children: [for (final b in boops) _BoopCard(b)])),
              ),
            ]),
    );
  }
}

/// The trigger line of a boop; the watched cat or project is shown by name.
String _when(WidgetRef ref, Boop b) {
  String agentName() => ref.watch(agentsProvider).value?.where((a) => a.id == b.watchedId).firstOrNull?.name ?? '';
  if (b.isWatch) return b.whenWatched(agentName());
  if (b.isQueueDrained) return b.whenDrained(agentName());
  if (b.isProjectIdle) return b.whenProject(ref.watch(projectsProvider).value?.where((p) => p.id == b.watchedProject).firstOrNull?.name ?? '');
  return b.when;
}

class _BoopCard extends ConsumerWidget {
  final Boop b;
  const _BoopCard(this.b);
  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final api = ref.read(apiProvider);
    void refresh() => ref.invalidate(boopsProvider);
    // a boop of a replicated cat is edited on its owner node
    final readOnly = isReplicaAgent(b.agentId, ref.watch(agentsProvider).value ?? const <Agent>[]);
    return Opacity(
      opacity: b.enabled ? 1 : .55,
      child: Container(
        margin: const EdgeInsets.symmetric(vertical: 6),
        padding: const EdgeInsets.all(12),
        decoration: BoxDecoration(color: C.panel, border: Border.all(color: C.line), borderRadius: BorderRadius.circular(10)),
        child: Row(crossAxisAlignment: CrossAxisAlignment.start, children: [
          Padding(padding: const EdgeInsets.only(top: 14, right: 8), child: Tooltip(message: b.enabled ? 'Active' : 'Paused', child: Container(width: 8, height: 8, decoration: BoxDecoration(color: b.enabled ? C.ok : C.dim, shape: BoxShape.circle)))),
          AgentCat(agentId: b.agentId, seed: b.avatarSeed, size: 34),
          const SizedBox(width: 12),
          Expanded(
            child: Column(crossAxisAlignment: CrossAxisAlignment.start, children: [
              Text(b.name, style: const TextStyle(fontWeight: FontWeight.w600)),
              const SizedBox(height: 2),
              Wrap(spacing: 6, runSpacing: 4, children: [
                Pill(b.agentName.isEmpty ? 'cat missing' : b.agentName),
                Pill(_when(ref, b), icon: b.isNodeStart ? Icons.power_settings_new : b.hasOnce ? Icons.visibility_outlined : Icons.schedule),
                if (b.hasOnce) Pill(b.once ? 'once' : 'every time', icon: b.once ? Icons.looks_one_outlined : Icons.repeat),
                if (b.enabled && !b.isNodeStart && b.nextFireAt > 0) Pill('next in ${resetsIn(b.nextFireAt)}'),
                if (!b.enabled) const Pill('paused'),
                if (b.lastFiredAt > 0) Pill('last boop ${relTime(b.lastFiredAt)} · ${b.fireCount}×'),
              ]),
              if (b.prompt.isNotEmpty) Padding(padding: const EdgeInsets.only(top: 6), child: Text(b.prompt, maxLines: 3, overflow: TextOverflow.ellipsis, style: const TextStyle(color: C.dim, fontSize: 12.5))),
              if (b.lastError.isNotEmpty) Padding(padding: const EdgeInsets.only(top: 6), child: Text(b.lastError, style: const TextStyle(color: C.warn, fontSize: 12))),
            ]),
          ),
          const SizedBox(width: 8),
          TinyIcon(b.enabled ? Icons.pause : Icons.play_arrow, b.enabled ? 'Pause' : 'Resume', readOnly ? null : () async {
            await guarded(context, () => api.patchBoop(b.id, {'enabled': !b.enabled}));
            refresh();
          }),
          TinyIcon(Icons.touch_app_outlined, 'Boop now', readOnly ? null : () async {
            await guarded(context, () => api.fireBoop(b.id), ok: '${b.agentName} booped');
            refresh();
          }),
          TinyIcon(Icons.edit_outlined, 'Edit', readOnly ? null : () => showBoopDialog(context, ref, existing: b)),
          TinyIcon(Icons.delete_outline, 'Delete', readOnly ? null : () async {
            await guarded(context, () => api.deleteBoop(b.id));
            refresh();
          }),
        ]),
      ),
    );
  }
}

Future<void> showBoopDialog(BuildContext context, WidgetRef ref, {Boop? existing}) => showDialog<void>(context: context, builder: (_) => _BoopDialog(existing: existing));

class _BoopDialog extends ConsumerStatefulWidget {
  final Boop? existing;
  const _BoopDialog({this.existing});
  @override
  ConsumerState<_BoopDialog> createState() => _BoopDialogState();
}

class _BoopDialogState extends ConsumerState<_BoopDialog> {
  final name = TextEditingController(), prompt = TextEditingController(), every = TextEditingController(text: '30'), tokens = TextEditingController(text: '100000');
  String? agentId, watchAgent, watchProject;
  String kind = 'daily';
  TimeOfDay time = const TimeOfDay(hour: 9, minute: 0);
  DateTime date = DateTime.now().add(const Duration(days: 1));
  final Set<int> days = {};
  bool hours = false, once = true;
  late String source;

  bool get _watch => source == 'cat_context' || source == 'cat_idle';
  bool get _hasOnce => _watch || source == 'project_idle' || source == 'queue_drained';

  @override
  void initState() {
    super.initState();
    final b = widget.existing;
    source = b?.source ?? 'schedule';
    if (b == null) return;
    name.text = b.name;
    prompt.text = b.prompt;
    agentId = b.agentId;
    watchAgent = b.watchedId.isEmpty ? null : b.watchedId;
    watchProject = b.watchedProject.isEmpty ? null : b.watchedProject;
    once = b.once;
    if (jInt(b.config['tokens']) > 0) tokens.text = '${jInt(b.config['tokens'])}';
    final c = b.config;
    kind = (c['kind'] ?? 'daily').toString();
    final t = (c['time'] ?? '09:00').toString().split(':');
    if (t.length == 2) time = TimeOfDay(hour: int.tryParse(t[0]) ?? 9, minute: int.tryParse(t[1]) ?? 0);
    if (c['days'] is List) days.addAll((c['days'] as List).map((e) => (e as num).toInt()));
    if (kind == 'once' && c['at'] is num) {
      date = DateTime.fromMillisecondsSinceEpoch((c['at'] as num).toInt());
      time = TimeOfDay(hour: date.hour, minute: date.minute);
    }
    if (kind == 'interval') {
      final m = (c['every_mins'] as num?)?.toInt() ?? 30;
      hours = m % 60 == 0;
      every.text = '${hours ? m ~/ 60 : m}';
    }
  }

  @override
  void dispose() {
    name.dispose();
    prompt.dispose();
    every.dispose();
    tokens.dispose();
    super.dispose();
  }

  String get _hhmm => '${time.hour.toString().padLeft(2, '0')}:${time.minute.toString().padLeft(2, '0')}';

  Json _config() {
    if (source == 'project_idle') return {'project': watchProject ?? '', 'once': once};
    if (source == 'queue_drained') return {'agent': watchAgent ?? '', 'once': once};
    if (_watch) {
      return {'agent': watchAgent ?? '', if (source == 'cat_context') 'tokens': int.tryParse(tokens.text.trim()) ?? 0, 'once': once};
    }
    switch (kind) {
      case 'once':
        return {'kind': 'once', 'at': DateTime(date.year, date.month, date.day, time.hour, time.minute).millisecondsSinceEpoch};
      case 'interval':
        final n = int.tryParse(every.text.trim()) ?? 0;
        return {'kind': 'interval', 'every_mins': hours ? n * 60 : n};
      default:
        return {'kind': kind, 'time': _hhmm, 'days': (days.toList()..sort())};
    }
  }

  @override
  Widget build(BuildContext context) {
    final agents = (ref.watch(agentsProvider).value ?? const <Agent>[]);
    const names = ['Sun', 'Mon', 'Tue', 'Wed', 'Thu', 'Fri', 'Sat'];
    final order = [1, 2, 3, 4, 5, 6, 0];
    final projects = ref.watch(projectsProvider).value ?? const <Project>[];
    final pickable = source == 'queue_drained' ? [for (final a in agents) if (a.isPurrvisor) a] : agents;
    final isNew = widget.existing == null;
    return AlertDialog(
      title: Text(isNew ? 'New boop' : 'Edit boop'),
      content: SizedBox(
        width: 520,
        child: SingleChildScrollView(
          child: Column(mainAxisSize: MainAxisSize.min, crossAxisAlignment: CrossAxisAlignment.start, children: [
            Labeled('Name', TextField(controller: name, decoration: const InputDecoration(hintText: 'Morning stand-up'))),
            Labeled(
                'Cat to boop',
                DropdownButtonFormField<String>(
                  key: ValueKey(agentId),
                  initialValue: agents.any((a) => a.id == agentId) ? agentId : null,
                  isExpanded: true,
                  items: [for (final a in agents) DropdownMenuItem(value: a.id, child: Text('${a.name}${a.isPurrvisor ? ' (Purrvisor)' : ''}'))],
                  onChanged: (v) => setState(() => agentId = v),
                )),
            Labeled('What to tell it', TextField(controller: prompt, minLines: 3, maxLines: 8, decoration: const InputDecoration(hintText: 'Check the open PRs and post a Purr with what needs attention.'))),
            Labeled(
                'Boop source',
                DropdownButtonFormField<String>(
                  initialValue: source,
                  items: [
                    const DropdownMenuItem(value: 'schedule', child: Text('Schedule')),
                    const DropdownMenuItem(value: 'node_start', child: Text('On node start')),
                    const DropdownMenuItem(value: 'cat_context', child: Text('Cat context size')),
                    const DropdownMenuItem(value: 'cat_idle', child: Text('Cat idle')),
                    const DropdownMenuItem(value: 'project_idle', child: Text('Project idle')),
                    const DropdownMenuItem(value: 'queue_drained', child: Text('Work queue drained')),
                    if (!const {'schedule', 'node_start', 'cat_context', 'cat_idle', 'project_idle', 'queue_drained'}.contains(source)) DropdownMenuItem(value: source, child: Text(source)),
                  ],
                  onChanged: (v) => setState(() => source = v ?? 'schedule'),
                )),
            if (_hasOnce) ...[
              if (source == 'project_idle')
                Labeled(
                    'Watched project',
                    DropdownButtonFormField<String>(
                      key: ValueKey('project-$watchProject'),
                      initialValue: projects.any((p) => p.id == watchProject) ? watchProject : null,
                      isExpanded: true,
                      items: [for (final p in projects) DropdownMenuItem(value: p.id, child: Text(p.name))],
                      onChanged: (v) => setState(() => watchProject = v),
                    ))
              else
                Labeled(
                    source == 'queue_drained' ? 'Purrvisor whose queue to watch' : 'Watched cat',
                    DropdownButtonFormField<String>(
                      key: ValueKey(watchAgent),
                      initialValue: pickable.any((a) => a.id == watchAgent) ? watchAgent : null,
                      isExpanded: true,
                      items: [for (final a in pickable) DropdownMenuItem(value: a.id, child: Text(a.name))],
                      onChanged: (v) => setState(() => watchAgent = v),
                    )),
              if (source == 'cat_context') Labeled('Context tokens', TextField(controller: tokens, keyboardType: TextInputType.number, decoration: const InputDecoration(hintText: '100000'))),
              SwitchListTile(
                value: once,
                onChanged: (v) => setState(() => once = v),
                title: const Text('Once'),
                subtitle: Text(switch (source) { 'cat_context' => 'Delete the boop after it fires. Off: it fires again each time the cat climbs back to the size.', 'project_idle' => 'Delete the boop after it fires. Off: it fires again each time the project goes quiet.', 'queue_drained' => 'Delete the boop after it fires. Off: it fires again each time the queue is emptied by a completed item.', _ => 'Delete the boop after it fires. Off: it fires again each time the cat goes idle.' }, style: const TextStyle(color: C.dim, fontSize: 12)),
                dense: true,
                contentPadding: EdgeInsets.zero,
              ),
            ],
            if (source == 'node_start')
              const Padding(
                padding: EdgeInsets.only(bottom: 12),
                child: Text('Fires once each time the node starts, about 5 seconds after it comes up. There is no next time to set.', style: TextStyle(color: C.dim, fontSize: 12)),
              ),
            if (source == 'schedule') ...[
              SegmentedButton<String>(
                segments: const [ButtonSegment(value: 'once', label: Text('Once')), ButtonSegment(value: 'daily', label: Text('Daily')), ButtonSegment(value: 'weekly', label: Text('Weekly')), ButtonSegment(value: 'interval', label: Text('Every…'))],
                selected: {kind},
                onSelectionChanged: (s) => setState(() => kind = s.first),
              ),
              const SizedBox(height: 12),
              if (kind == 'once')
                Row(children: [
                  OutlinedButton.icon(
                      icon: const Icon(Icons.calendar_today, size: 14),
                      label: Text('${date.year}-${date.month.toString().padLeft(2, '0')}-${date.day.toString().padLeft(2, '0')}'),
                      onPressed: () async {
                        final d = await showDatePicker(context: context, initialDate: date, firstDate: DateTime.now(), lastDate: DateTime.now().add(const Duration(days: 3650)));
                        if (d != null) setState(() => date = d);
                      }),
                  const SizedBox(width: 8),
                  _timeButton(),
                ]),
              if (kind == 'daily' || kind == 'weekly') ...[
                _timeButton(),
                const SizedBox(height: 10),
                Text(kind == 'daily' ? 'Only on (leave empty for every day)' : 'On', style: const TextStyle(color: C.dim, fontSize: 12)),
                const SizedBox(height: 4),
                Wrap(spacing: 6, children: [
                  for (final d in order) FilterChip(label: Text(names[d]), selected: days.contains(d), onSelected: (v) => setState(() => v ? days.add(d) : days.remove(d))),
                ]),
              ],
              if (kind == 'interval')
                Row(children: [
                  const Text('Every '),
                  SizedBox(width: 80, child: TextField(controller: every, keyboardType: TextInputType.number)),
                  const SizedBox(width: 8),
                  DropdownButton<bool>(value: hours, items: const [DropdownMenuItem(value: false, child: Text('minutes')), DropdownMenuItem(value: true, child: Text('hours'))], onChanged: (v) => setState(() => hours = v ?? false)),
                ]),
            ],
          ]),
        ),
      ),
      actions: [
        TextButton(onPressed: () => Navigator.pop(context), child: const Text('Cancel')),
        FilledButton(
          onPressed: () async {
            final api = ref.read(apiProvider);
            final body = {'name': name.text.trim(), 'agent_id': agentId ?? '', 'prompt': prompt.text, 'source': source, 'config': source == 'node_start' ? <String, dynamic>{} : _config()};
            final ok = await guarded(context, () async {
              if (source == 'project_idle' && watchProject == null) throw ApiException('Pick the project to watch');
              if ((_watch || source == 'queue_drained') && watchAgent == null) throw ApiException(source == 'queue_drained' ? 'Pick the Purrvisor to watch' : 'Pick the cat to watch');
              if (isNew) {
                await api.createBoop(body);
              } else {
                await api.patchBoop(widget.existing!.id, body);
              }
            }, ok: isNew ? 'Boop created' : 'Saved');
            ref.invalidate(boopsProvider);
            if (ok && context.mounted) Navigator.pop(context);
          },
          child: Text(isNew ? 'Create' : 'Save'),
        ),
      ],
    );
  }

  Widget _timeButton() => OutlinedButton.icon(
      icon: const Icon(Icons.schedule, size: 14),
      label: Text(_hhmm),
      onPressed: () async {
        final t = await showTimePicker(context: context, initialTime: time, builder: (c, w) => MediaQuery(data: MediaQuery.of(c).copyWith(alwaysUse24HourFormat: true), child: w!));
        if (t != null) setState(() => time = t);
      });
}
