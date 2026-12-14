package controller

import (
	"fmt"
	"time"

	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/cache"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// eventReportingController names the operator as the reporter of its
// events.
const eventReportingController = "clusterpool.operators.educates.dev/operator"

// OperatorOptions configures the operator's controllers.
type OperatorOptions struct {
	// ClusterPodNamespace is the namespace the cluster pods run in, which
	// the chart creates.
	ClusterPodNamespace string

	// ReleaseTimeout bounds how long a claim being deleted waits for its
	// cluster pod to go before it goes anyway.
	ReleaseTimeout time.Duration

	// SweepInterval is how often the sweep deletes the claimed cluster pods
	// whose claim is gone.
	SweepInterval time.Duration
}

// The defaults of the operator's options, which its flags take unless
// given others.
const (
	// DefaultReleaseTimeout bounds how long a claim being deleted waits for
	// its cluster pod to go.
	DefaultReleaseTimeout = 2 * time.Minute

	// DefaultSweepInterval is how often the sweep runs.
	DefaultSweepInterval = time.Minute
)

// CacheOptions returns the manager's cache options. The operator's grants
// on pods, Services, NetworkPolicies and Secrets are in the cluster pods'
// namespace alone, so it caches them there alone.
func CacheOptions(options OperatorOptions) cache.Options {
	inClusterPodNamespace := cache.ByObject{
		Namespaces: map[string]cache.Config{options.ClusterPodNamespace: {}},
	}
	return cache.Options{
		ByObject: map[client.Object]cache.ByObject{
			&corev1.Pod{}:                 inClusterPodNamespace,
			&corev1.Service{}:             inClusterPodNamespace,
			&corev1.Secret{}:              inClusterPodNamespace,
			&networkingv1.NetworkPolicy{}: inClusterPodNamespace,
		},
	}
}

// SetupWithManager registers every controller of the operator.
func SetupWithManager(mgr ctrl.Manager, options OperatorOptions) error {
	recorder := mgr.GetEventRecorder(eventReportingController)
	pods := &clusterPods{
		client:    mgr.GetClient(),
		apiReader: mgr.GetAPIReader(),
		namespace: options.ClusterPodNamespace,
		recorder:  recorder,
	}
	if err := (&ClusterPoolReconciler{
		Client:   mgr.GetClient(),
		Recorder: recorder,
		pods:     pods,
	}).SetupWithManager(mgr); err != nil {
		return fmt.Errorf("set up the cluster pool controller: %w", err)
	}
	if err := (&ClusterClaimReconciler{
		Client:         mgr.GetClient(),
		APIReader:      mgr.GetAPIReader(),
		Recorder:       recorder,
		ReleaseTimeout: options.ReleaseTimeout,
		pods:           pods,
	}).SetupWithManager(mgr); err != nil {
		return fmt.Errorf("set up the cluster claim controller: %w", err)
	}
	if err := mgr.Add(&clusterPodSweep{
		pods:     pods,
		interval: options.SweepInterval,
	}); err != nil {
		return fmt.Errorf("set up the sweep of cluster pods: %w", err)
	}
	return nil
}
