package main

import (
	"crypto/tls"
	"errors"
	"flag"
	"os"
	"time"

	"k8s.io/apimachinery/pkg/runtime"
	utilruntime "k8s.io/apimachinery/pkg/util/runtime"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/healthz"
	"sigs.k8s.io/controller-runtime/pkg/log/zap"
	metricsserver "sigs.k8s.io/controller-runtime/pkg/metrics/server"

	clusterpoolv1alpha1 "github.com/jorgemoralespou/cluster-pool-educates-operator/api/v1alpha1"
	"github.com/jorgemoralespou/cluster-pool-educates-operator/internal/controller"
)

// leaderElectionID names the Lease the active replica holds in the
// operator's namespace.
const leaderElectionID = "clusterpool.operators.educates.dev"

var (
	scheme   = runtime.NewScheme()
	setupLog = ctrl.Log.WithName("setup")
)

func init() {
	utilruntime.Must(clientgoscheme.AddToScheme(scheme))
	utilruntime.Must(clusterpoolv1alpha1.AddToScheme(scheme))
}

func main() {
	var metricsAddr string
	var probeAddr string
	var enableLeaderElection bool
	var secureMetrics bool
	var enableHTTP2 bool
	var clusterPodNamespace string
	var releaseTimeout time.Duration
	var sweepInterval time.Duration

	flag.StringVar(&metricsAddr, "metrics-bind-address", "0",
		"The address the metrics endpoint binds to. Use 0 to disable it.")
	flag.StringVar(&probeAddr, "health-probe-bind-address", ":8081",
		"The address the health probe endpoint binds to.")
	flag.BoolVar(&enableLeaderElection, "leader-elect", false,
		"Hold a Lease in the operator's namespace, so only one replica is active. "+
			"Needs OPERATOR_NAMESPACE.")
	flag.BoolVar(&secureMetrics, "metrics-secure", true,
		"Serve metrics over HTTPS rather than HTTP.")
	flag.BoolVar(&enableHTTP2, "enable-http2", false,
		"Enable HTTP/2 on the metrics server.")
	flag.StringVar(&clusterPodNamespace, "cluster-pod-namespace", "",
		"The namespace the cluster pods run in, which the chart creates. Required.")
	flag.DurationVar(&releaseTimeout, "release-timeout", controller.DefaultReleaseTimeout,
		"How long a cluster claim being deleted waits, at most, for its cluster pod to go before it goes anyway.")
	flag.DurationVar(&sweepInterval, "sweep-interval", controller.DefaultSweepInterval,
		"How often the claimed cluster pods whose cluster claim is gone are deleted.")

	opts := zap.Options{Development: false}
	opts.BindFlags(flag.CommandLine)
	flag.Parse()

	ctrl.SetLogger(zap.New(zap.UseFlagOptions(&opts)))

	// The Lease lives in the operator's own namespace, which the chart sets
	// from the pod's metadata. Required rather than guessed: a wrong guess
	// would put the Lease where the operator may not write.
	operatorNamespace := os.Getenv("OPERATOR_NAMESPACE")
	if enableLeaderElection && operatorNamespace == "" {
		setupLog.Error(errors.New("OPERATOR_NAMESPACE is not set"),
			"leader election needs the operator's namespace to hold its Lease in")
		os.Exit(1)
	}

	if clusterPodNamespace == "" {
		setupLog.Error(errors.New("--cluster-pod-namespace is not set"),
			"the operator needs the namespace its cluster pods run in")
		os.Exit(1)
	}
	if releaseTimeout <= 0 || sweepInterval <= 0 {
		setupLog.Error(errors.New("--release-timeout and --sweep-interval must be positive"),
			"the operator needs a release timeout and a sweep interval",
			"release-timeout", releaseTimeout.String(), "sweep-interval", sweepInterval.String())
		os.Exit(1)
	}
	options := controller.OperatorOptions{
		ClusterPodNamespace: clusterPodNamespace,
		ReleaseTimeout:      releaseTimeout,
		SweepInterval:       sweepInterval,
	}

	// HTTP/2 is off unless asked for: it has had a run of CVEs
	// (CVE-2023-44487, CVE-2023-39325) and nothing here needs it.
	var tlsOpts []func(*tls.Config)
	if !enableHTTP2 {
		tlsOpts = append(tlsOpts, func(c *tls.Config) {
			c.NextProtos = []string{"http/1.1"}
		})
	}

	mgr, err := ctrl.NewManager(ctrl.GetConfigOrDie(), ctrl.Options{
		Scheme: scheme,
		Cache:  controller.CacheOptions(options),
		Metrics: metricsserver.Options{
			BindAddress:   metricsAddr,
			SecureServing: secureMetrics,
			TLSOpts:       tlsOpts,
		},
		HealthProbeBindAddress:  probeAddr,
		LeaderElection:          enableLeaderElection,
		LeaderElectionID:        leaderElectionID,
		LeaderElectionNamespace: operatorNamespace,
		// The process exits as soon as the manager stops, so it gives up the
		// Lease on the way out, and a replacement replica takes it at once
		// rather than after the Lease expires.
		LeaderElectionReleaseOnCancel: true,
	})
	if err != nil {
		setupLog.Error(err, "unable to create the manager")
		os.Exit(1)
	}

	if err := controller.SetupWithManager(mgr, options); err != nil {
		setupLog.Error(err, "unable to set up the controllers")
		os.Exit(1)
	}

	if err := mgr.AddHealthzCheck("healthz", healthz.Ping); err != nil {
		setupLog.Error(err, "unable to set up the health check")
		os.Exit(1)
	}
	if err := mgr.AddReadyzCheck("readyz", healthz.Ping); err != nil {
		setupLog.Error(err, "unable to set up the ready check")
		os.Exit(1)
	}

	setupLog.Info("starting the manager")
	if err := mgr.Start(ctrl.SetupSignalHandler()); err != nil {
		setupLog.Error(err, "the manager stopped with an error")
		os.Exit(1)
	}
}
