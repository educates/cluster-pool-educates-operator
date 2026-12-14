package controller

import (
	"context"
	"encoding/json"
	"fmt"
	"hash/fnv"
	"slices"
	"strconv"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"sigs.k8s.io/controller-runtime/pkg/client"
	logf "sigs.k8s.io/controller-runtime/pkg/log"

	clusterpoolv1alpha1 "github.com/jorgemoralespou/cluster-pool-educates-operator/api/v1alpha1"
)

// poolEventReasonClusterPodFailed is the reason of the event on a pool when
// one of its cluster pods fails, and is deleted for it.
const poolEventReasonClusterPodFailed = "ClusterPodFailed"

// retire deletes the cluster pods a pool no longer keeps: those that
// failed, claimed ones included, and unclaimed ones of an older template
// or past its warm count. It returns the pods left, and how long until the
// next of them passes the pool's startup timeout, or zero when none is
// starting.
func (r *ClusterPoolReconciler) retire(ctx context.Context, pool *clusterpoolv1alpha1.ClusterPool,
	pods []corev1.Pod) ([]corev1.Pod, time.Duration, error) {
	pods, untilTimeout, err := r.deleteFailed(ctx, pool, pods)
	if err != nil {
		return nil, 0, err
	}
	if pods, err = r.deleteOutdated(ctx, pool, pods); err != nil {
		return nil, 0, err
	}
	if pods, err = r.deleteExcess(ctx, pool, pods); err != nil {
		return nil, 0, err
	}
	return pods, untilTimeout, nil
}

// deleteFailed deletes a pool's cluster pods that failed, claimed ones
// included, with an event on the pool for each. It returns the pods left,
// and how long until the next of them passes the pool's startup timeout,
// or zero when none is starting.
func (r *ClusterPoolReconciler) deleteFailed(ctx context.Context, pool *clusterpoolv1alpha1.ClusterPool,
	pods []corev1.Pod) ([]corev1.Pod, time.Duration, error) {
	now := time.Now()
	timeout := startupTimeout(pool)

	failures := map[string]string{}
	var failed []*corev1.Pod
	var next time.Duration
	for i := range pods {
		pod := &pods[i]
		if failure := clusterPodFailure(pod, timeout, now); failure != "" {
			failures[pod.Name] = failure
			failed = append(failed, pod)
			continue
		}
		if err := r.pods.recordFirstReady(ctx, pod, now); err != nil {
			return nil, 0, err
		}
		if !wasReady(pod) {
			next = sooner(next, pod.CreationTimestamp.Add(timeout).Sub(now))
		}
	}
	left, err := r.retireEach(ctx, pods, failed, func(pod *corev1.Pod) {
		logf.FromContext(ctx).Info("deleted a failed cluster pod", "pod", pod.Name, "failure", failures[pod.Name])
		r.Recorder.Eventf(pool, pod, corev1.EventTypeWarning, poolEventReasonClusterPodFailed, actionDelete,
			"%s", failures[pod.Name])
	})
	if err != nil {
		return nil, 0, err
	}
	return left, next, nil
}

// retireEach deletes each of the pods to retire, of a pool's pods, unless
// it changed since it was read, as when a claim bound it meanwhile, and
// calls retired for each it deletes. It returns the pool's pods left.
func (r *ClusterPoolReconciler) retireEach(ctx context.Context, pods []corev1.Pod, retiring []*corev1.Pod,
	retired func(*corev1.Pod)) ([]corev1.Pod, error) {
	gone := map[string]bool{}
	for _, pod := range retiring {
		deleted, err := r.pods.deleteUnchanged(ctx, pod)
		if err != nil {
			return nil, err
		}
		if deleted {
			gone[pod.Name] = true
			retired(pod)
		}
	}
	return slices.DeleteFunc(pods, func(pod corev1.Pod) bool { return gone[pod.Name] }), nil
}

// clusterPodFailure says how a cluster pod failed, or returns "" when it
// has not: it exited, or it is not ready within its pool's startup
// timeout. A pod that was ready once has passed its start, so it does not
// time out when its readiness probe later fails for a while.
func clusterPodFailure(pod *corev1.Pod, timeout time.Duration, now time.Time) string {
	switch {
	case hasEnded(pod):
		return endMessage(pod)
	case !wasReady(pod) && !now.Before(pod.CreationTimestamp.Add(timeout)):
		return fmt.Sprintf("Cluster pod %s was not ready within the startup timeout of %s.", pod.Name, timeout)
	}
	return ""
}

// hasEnded reports whether a cluster pod has ended. Its restartPolicy is
// Never, so the pod ends when its container does, whatever the exit code,
// or when the kubelet evicts it.
func hasEnded(pod *corev1.Pod) bool {
	return pod.Status.Phase == corev1.PodFailed || pod.Status.Phase == corev1.PodSucceeded
}

// endMessage says why a cluster pod ended: the kubelet's reason, as when
// it evicts a pod past its Docker storage, or else its container's exit
// code and the termination message the image wrote.
func endMessage(pod *corev1.Pod) string {
	if pod.Status.Reason != "" {
		if message := strings.TrimSpace(pod.Status.Message); message != "" {
			return fmt.Sprintf("Cluster pod %s ended: %s: %s", pod.Name, pod.Status.Reason, message)
		}
		return fmt.Sprintf("Cluster pod %s ended: %s.", pod.Name, pod.Status.Reason)
	}
	for _, status := range pod.Status.ContainerStatuses {
		terminated := status.State.Terminated
		if status.Name != clusterPodContainer || terminated == nil {
			continue
		}
		if message := strings.TrimSpace(terminated.Message); message != "" {
			return fmt.Sprintf("Cluster pod %s exited with code %d: %s", pod.Name, terminated.ExitCode, message)
		}
		return fmt.Sprintf("Cluster pod %s exited with code %d.", pod.Name, terminated.ExitCode)
	}
	return fmt.Sprintf("Cluster pod %s ended.", pod.Name)
}

// wasReady reports whether a cluster pod is ready, or the operator saw it
// ready before.
func wasReady(pod *corev1.Pod) bool {
	_, recorded := pod.Annotations[clusterpoolv1alpha1.AnnotationFirstReady]
	return recorded || isReady(pod)
}

// recordFirstReady records on a ready cluster pod that it was ready, the
// first time the operator sees it so.
func (c *clusterPods) recordFirstReady(ctx context.Context, pod *corev1.Pod, now time.Time) error {
	if _, recorded := pod.Annotations[clusterpoolv1alpha1.AnnotationFirstReady]; recorded || !isReady(pod) {
		return nil
	}
	patch := client.MergeFrom(pod.DeepCopy())
	if pod.Annotations == nil {
		pod.Annotations = map[string]string{}
	}
	pod.Annotations[clusterpoolv1alpha1.AnnotationFirstReady] = now.UTC().Format(time.RFC3339)
	if err := c.client.Patch(ctx, pod, patch); client.IgnoreNotFound(err) != nil {
		return fmt.Errorf("record that the cluster pod %s was ready: %w", pod.Name, err)
	}
	return nil
}

// deleteOutdated deletes a pool's unclaimed cluster pods of an older
// template, so the pool replaces them with pods of its current one. A
// claimed pod runs on until its claim releases it.
func (r *ClusterPoolReconciler) deleteOutdated(ctx context.Context, pool *clusterpoolv1alpha1.ClusterPool,
	pods []corev1.Pod) ([]corev1.Pod, error) {
	current := templateHash(pool.Spec.Template)
	var outdated []*corev1.Pod
	for i := range pods {
		if !isClaimed(&pods[i]) && pods[i].Labels[clusterpoolv1alpha1.LabelTemplateHash] != current {
			outdated = append(outdated, &pods[i])
		}
	}
	return r.retireEach(ctx, pods, outdated, func(pod *corev1.Pod) {
		logf.FromContext(ctx).Info("deleted a cluster pod of an older template", "pod", pod.Name)
	})
}

// templateHash returns a hash of a cluster pod template, which tells the
// pods of one template from those of another.
func templateHash(template clusterpoolv1alpha1.ClusterPodTemplate) string {
	// A template always encodes: it was decoded from JSON.
	encoded, _ := json.Marshal(template)
	hash := fnv.New64a()
	_, _ = hash.Write(encoded)
	return strconv.FormatUint(hash.Sum64(), 36)
}

// deleteExcess deletes the unclaimed cluster pods a pool keeps past its
// warm count, as when warm is lowered: the least ready first, so starting
// pods go before ready ones, and the newest starting ones first.
func (r *ClusterPoolReconciler) deleteExcess(ctx context.Context, pool *clusterpoolv1alpha1.ClusterPool,
	pods []corev1.Pod) ([]corev1.Pod, error) {
	var unclaimed []*corev1.Pod
	for i := range pods {
		if !isClaimed(&pods[i]) {
			unclaimed = append(unclaimed, &pods[i])
		}
	}
	excess := len(unclaimed) - int(pool.Spec.Warm)
	if excess <= 0 {
		return pods, nil
	}
	slices.SortFunc(unclaimed, func(a, b *corev1.Pod) int {
		switch {
		case nearerToReady(a, b):
			return 1
		case nearerToReady(b, a):
			return -1
		}
		return 0
	})

	return r.retireEach(ctx, pods, unclaimed[:excess], func(pod *corev1.Pod) {
		logf.FromContext(ctx).Info("deleted a cluster pod past the warm count", "pod", pod.Name)
	})
}

// startupTimeout returns how long a pool's cluster pods have to become
// ready.
func startupTimeout(pool *clusterpoolv1alpha1.ClusterPool) time.Duration {
	if pool.Spec.StartupTimeout == nil {
		return clusterpoolv1alpha1.DefaultStartupTimeout
	}
	return pool.Spec.StartupTimeout.Duration
}

// sooner returns the shorter of two waits, where a wait of zero is none.
func sooner(wait, other time.Duration) time.Duration {
	if wait == 0 || other < wait {
		return other
	}
	return wait
}

// deleteUnchanged deletes a cluster pod unless it changed since it was
// read, as when a claim bound it meanwhile, and reports whether it did. A
// pod already gone counts as deleted.
func (c *clusterPods) deleteUnchanged(ctx context.Context, pod *corev1.Pod) (bool, error) {
	err := c.client.Delete(ctx, pod, client.Preconditions{UID: &pod.UID, ResourceVersion: &pod.ResourceVersion})
	switch {
	case apierrors.IsConflict(err):
		return false, nil
	case err != nil && !apierrors.IsNotFound(err):
		return false, fmt.Errorf("delete the cluster pod %s: %w", pod.Name, err)
	}
	return true, nil
}
