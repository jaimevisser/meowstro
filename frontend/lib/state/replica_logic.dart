import 'package:meowstro/models/models.dart';

/// A cat on another node is greyed while its owner node is known and offline.
bool ownerOffline(Agent a, List<MNode> nodes) {
  if (!a.replica) return false;
  final owner = nodes.where((n) => n.id == a.nodeId).firstOrNull;
  return owner != null && !owner.online;
}

/// Why a replicated cat is read-only here: its owner runs it.
String replicaNote(Agent a) => 'Runs on ${a.nodeName.isEmpty ? 'another cat tree' : a.nodeName}. Read-only here.';

/// A cat's left-pane subtitle with the owner first for replicas ("on lab-box · Kitchen").
String withOwner(Agent a, String sub) {
  if (!a.replica) return sub;
  return ['on ${a.nodeName.isEmpty ? 'another cat tree' : a.nodeName}', if (sub.isNotEmpty) sub].join(' · ');
}

/// Whether the cat with [agentId] is a replica (false when unknown).
bool isReplicaAgent(String agentId, List<Agent> agents) => agents.where((a) => a.id == agentId).firstOrNull?.replica ?? false;
