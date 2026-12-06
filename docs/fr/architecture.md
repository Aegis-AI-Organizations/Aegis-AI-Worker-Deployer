# Architecture du Deployer : moteur de rendu de sandbox

Le **worker Deployer Aegis AI** est un worker Temporal en **Go** qui construit la sandbox de chaque scan dans Kubernetes puis la détruit. Voir [l'API](./api.md) pour ses activités.

## Conception

1. **Topologie fournie par Brain.** Le Deployer rend la topologie reçue dans `CreateSandbox` ; il n'interroge pas Neo4j lui-même.
2. **Namespace dédié.** Chaque scan reçoit `aegis-war-room-<scan_id>`, pas un nom `sandbox-*`.
3. **Orchestration.** Brain le pilote via des activités Temporal sur `DEPLOYER_TASK_QUEUE`.

## Isolation telle qu'implémentée

- **NetworkPolicy :** le worker crée des NetworkPolicy `networking.k8s.io/v1` ordinaires, limitées au namespace, avec egress refusé par défaut, exceptions DNS et mock externe et flux de topologie déclarés. Il ne crée pas de policies Cilium à l'échelle du cluster.
- **Runtime :** une RuntimeClass est optionnelle (`SANDBOX_RUNTIME_CLASS`). Si elle est vide ou indisponible, le worker se replie sur le runtime par défaut du cluster : gVisor n'est donc pas garanti. Voir [gVisor](../Infra/gvisor-sandbox.md).
- **Limites :** des ResourceQuota et LimitRange par scan sont appliquées.
- **Fidélité :** le rendu couvre les champs de topologie pris en charge (workloads, services, démarrage, fichiers, ressources, contextes de sécurité, readiness), pas le contexte de sécurité exact de la cible réelle, ni les groupes d'autoscaling, ingress ou load balancers.

La mise à l'échelle KEDA et le RBAC de moindre privilège du service account du worker relèvent de la configuration de déploiement, non vérifiée ici.

## Flux

```mermaid
graph TD
    Brain[Workflow Brain] -- "CreateSandbox(topologie)" --> Deployer[Worker Deployer]
    Deployer -- "rendu" --> K8s[Namespace Kubernetes]
    K8s --> Sandbox[Workloads sandbox]
    Deployer -- "endpoints et résumé" --> Brain
```
