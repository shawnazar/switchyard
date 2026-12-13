/*
Copyright 2026 The switchyard Authors.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package main

import (
	"crypto/tls"
	"flag"
	"os"
	"strings"
	"time"

	// Import all Kubernetes client auth plugins (e.g. Azure, GCP, OIDC, etc.)
	// to ensure that exec-entrypoint and run can make use of them.
	_ "k8s.io/client-go/plugin/pkg/client/auth"

	batchv1 "k8s.io/api/batch/v1"
	coordinationv1 "k8s.io/api/coordination/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/selection"
	utilruntime "k8s.io/apimachinery/pkg/util/runtime"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/cache"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/healthz"
	"sigs.k8s.io/controller-runtime/pkg/log/zap"
	"sigs.k8s.io/controller-runtime/pkg/metrics/filters"
	metricsserver "sigs.k8s.io/controller-runtime/pkg/metrics/server"
	"sigs.k8s.io/controller-runtime/pkg/webhook"

	switchyardv1alpha1 "github.com/shawnazar/switchyard/api/v1alpha1"
	"github.com/shawnazar/switchyard/internal/controller"
	"github.com/shawnazar/switchyard/internal/job"
	"github.com/shawnazar/switchyard/internal/slots"
	// +kubebuilder:scaffold:imports
)

var (
	scheme   = runtime.NewScheme()
	setupLog = ctrl.Log.WithName("setup")
)

func init() {
	utilruntime.Must(clientgoscheme.AddToScheme(scheme))

	utilruntime.Must(switchyardv1alpha1.AddToScheme(scheme))
	// +kubebuilder:scaffold:scheme
}

// nolint:gocyclo
func main() {
	var metricsAddr string
	var metricsCertPath, metricsCertName, metricsCertKey string
	var webhookCertPath, webhookCertName, webhookCertKey string
	var webhookPort int
	var enableLeaderElection bool
	var probeAddr string
	var jobCfg job.Config
	var defaultCooldown time.Duration
	var secureMetrics bool
	var enableHTTP2 bool
	var operatorNamespace string
	var watchNamespaces []string
	var tlsOpts []func(*tls.Config)
	flag.StringVar(&metricsAddr, "metrics-bind-address", "0", "The address the metrics endpoint binds to. "+
		"Use :8443 for HTTPS or :8080 for HTTP, or leave as 0 to disable the metrics service.")
	flag.StringVar(&probeAddr, "health-probe-bind-address", ":8081", "The address the probe endpoint binds to.")
	flag.BoolVar(&enableLeaderElection, "leader-elect", false,
		"Enable leader election for controller manager. "+
			"Enabling this will ensure there is only one active controller manager.")
	flag.BoolVar(&secureMetrics, "metrics-secure", true,
		"If set, the metrics endpoint is served securely via HTTPS. Use --metrics-secure=false to use HTTP instead.")
	flag.StringVar(&webhookCertPath, "webhook-cert-path", "", "The directory that contains the webhook certificate.")
	flag.StringVar(&webhookCertName, "webhook-cert-name", "tls.crt", "The name of the webhook certificate file.")
	flag.StringVar(&webhookCertKey, "webhook-cert-key", "tls.key", "The name of the webhook key file.")
	flag.IntVar(&webhookPort, "webhook-port", 9443, "Port the webhook server listens on. "+
		"Defaults to 9443. Set -1 to disable the webhook server.")
	flag.StringVar(&metricsCertPath, "metrics-cert-path", "",
		"The directory that contains the metrics server certificate.")
	flag.StringVar(&metricsCertName, "metrics-cert-name", "tls.crt", "The name of the metrics server certificate file.")
	flag.StringVar(&metricsCertKey, "metrics-cert-key", "tls.key", "The name of the metrics server key file.")
	flag.StringVar(&operatorNamespace, "operator-namespace", os.Getenv("POD_NAMESPACE"),
		"Namespace of AgentAccounts and slot Leases. Defaults to $POD_NAMESPACE.")
	flag.StringVar(&jobCfg.CloneImage, "clone-image", "", "Clone init container image, pinned by digest. Required.")
	flag.StringVar(&jobCfg.UploaderImage, "uploader-image", "", "Uploader sidecar image, pinned by digest. Required.")
	flag.BoolVar(&jobCfg.Sandbox.Required, "sandbox-required", true,
		"Refuse tasks that would run without a sandbox RuntimeClass (ADR 0005). "+
			"Set false only on clusters without one, such as kind.")
	flag.StringVar(&jobCfg.Sandbox.DefaultRuntimeClass, "sandbox-runtime-class", "gvisor",
		"RuntimeClass for tasks that name none. Empty for none.")
	flag.Func("allowed-runtime-classes",
		"Comma-separated RuntimeClasses tasks may request. Empty allows only the default.",
		func(s string) error {
			for c := range strings.SplitSeq(s, ",") {
				if c = strings.TrimSpace(c); c != "" {
					jobCfg.Sandbox.AllowedRuntimeClasses = append(jobCfg.Sandbox.AllowedRuntimeClasses, c)
				}
			}
			return nil
		})
	flag.StringVar(&jobCfg.Proxy.HTTPSProxy, "job-https-proxy", "",
		"HTTP CONNECT proxy URL for job pods, set as HTTPS_PROXY and HTTP_PROXY. Empty means none.")
	flag.StringVar(&jobCfg.Proxy.NoProxy, "job-no-proxy", "",
		"Comma-separated hosts job pods reach without the proxy, set as NO_PROXY.")
	flag.Func("watch-namespaces",
		"Comma-separated namespaces whose AgentTasks the controller runs. Empty means all namespaces. "+
			"Set it when RBAC for Jobs and pods is granted per namespace.",
		func(s string) error {
			for ns := range strings.SplitSeq(s, ",") {
				if ns = strings.TrimSpace(ns); ns != "" {
					watchNamespaces = append(watchNamespaces, ns)
				}
			}
			return nil
		})
	flag.DurationVar(&defaultCooldown, "default-cooldown", time.Hour,
		"How long an account cools down after a usage limit with no reported reset time.")
	flag.BoolVar(&enableHTTP2, "enable-http2", false,
		"If set, HTTP/2 will be enabled for the metrics and webhook servers")
	opts := zap.Options{
		Development: true,
	}
	opts.BindFlags(flag.CommandLine)
	flag.Parse()

	ctrl.SetLogger(zap.New(zap.UseFlagOptions(&opts)))

	// if the enable-http2 flag is false (the default), http/2 should be disabled
	// due to its vulnerabilities. More specifically, disabling http/2 will
	// prevent from being vulnerable to the HTTP/2 Stream Cancellation and
	// Rapid Reset CVEs. For more information see:
	// - https://github.com/advisories/GHSA-qppj-fm5r-hxr3
	// - https://github.com/advisories/GHSA-4374-p667-p6c8
	disableHTTP2 := func(c *tls.Config) {
		setupLog.Info("Disabling HTTP/2")
		c.NextProtos = []string{"http/1.1"}
	}

	if !enableHTTP2 {
		tlsOpts = append(tlsOpts, disableHTTP2)
	}

	// Initial webhook TLS options
	webhookTLSOpts := tlsOpts
	webhookServerOptions := webhook.Options{
		TLSOpts: webhookTLSOpts,
		Port:    webhookPort,
	}

	if len(webhookCertPath) > 0 {
		setupLog.Info("Initializing webhook certificate watcher using provided certificates",
			"webhook-cert-path", webhookCertPath, "webhook-cert-name", webhookCertName, "webhook-cert-key", webhookCertKey)

		webhookServerOptions.CertDir = webhookCertPath
		webhookServerOptions.CertName = webhookCertName
		webhookServerOptions.KeyName = webhookCertKey
	}

	webhookServer := webhook.NewServer(webhookServerOptions)

	// Metrics endpoint is enabled in 'config/default/kustomization.yaml'. The Metrics options configure the server.
	// More info:
	// - https://pkg.go.dev/sigs.k8s.io/controller-runtime@v0.25.0/pkg/metrics/server
	// - https://book.kubebuilder.io/reference/metrics.html
	metricsServerOptions := metricsserver.Options{
		BindAddress:   metricsAddr,
		SecureServing: secureMetrics,
		TLSOpts:       tlsOpts,
	}

	if secureMetrics {
		// FilterProvider is used to protect the metrics endpoint with authn/authz.
		// These configurations ensure that only authorized users and service accounts
		// can access the metrics endpoint. The RBAC are configured in 'config/rbac/kustomization.yaml'. More info:
		// https://pkg.go.dev/sigs.k8s.io/controller-runtime@v0.25.0/pkg/metrics/filters#WithAuthenticationAndAuthorization
		metricsServerOptions.FilterProvider = filters.WithAuthenticationAndAuthorization
	}

	// If the certificate is not specified, controller-runtime will automatically
	// generate self-signed certificates for the metrics server. While convenient for development and testing,
	// this setup is not recommended for production.
	//
	// TODO(user): If you enable certManager, uncomment the following lines:
	// - [METRICS-WITH-CERTS] at config/default/kustomization.yaml to generate and use certificates
	// managed by cert-manager for the metrics server.
	// - [PROMETHEUS-WITH-CERTS] at config/prometheus/kustomization.yaml for TLS certification.
	if len(metricsCertPath) > 0 {
		setupLog.Info("Initializing metrics certificate watcher using provided certificates",
			"metrics-cert-path", metricsCertPath, "metrics-cert-name", metricsCertName, "metrics-cert-key", metricsCertKey)

		metricsServerOptions.CertDir = metricsCertPath
		metricsServerOptions.CertName = metricsCertName
		metricsServerOptions.KeyName = metricsCertKey
	}

	if operatorNamespace == "" {
		setupLog.Error(nil, "Set --operator-namespace or POD_NAMESPACE")
		os.Exit(1)
	}
	if jobCfg.CloneImage == "" || jobCfg.UploaderImage == "" {
		setupLog.Error(nil, "Set --clone-image and --uploader-image")
		os.Exit(1)
	}
	if !jobCfg.Sandbox.Required {
		setupLog.Info("Sandbox not required: tasks may run without a sandbox RuntimeClass and are marked Unsandboxed")
	}
	// Cache only switchyard's own Jobs and pods, not every one in the cluster.
	managed, err := labels.NewRequirement(job.TaskUIDLabel, selection.Exists, nil)
	if err != nil {
		setupLog.Error(err, "Building the label selector")
		os.Exit(1)
	}
	managedOnly := labels.NewSelector().Add(*managed)

	// AgentAccounts and slot Leases live only in the operator namespace; RBAC for them
	// can be a namespaced Role. Tasks, Jobs and pods are watched in watchNamespaces, or
	// in all namespaces when it is empty.
	operatorOnly := map[string]cache.Config{operatorNamespace: {}}
	cacheOpts := cache.Options{ByObject: map[client.Object]cache.ByObject{
		&switchyardv1alpha1.AgentAccount{}: {Namespaces: operatorOnly},
		&coordinationv1.Lease{}:            {Namespaces: operatorOnly},
		&batchv1.Job{}:                     {Label: managedOnly},
		&corev1.Pod{}:                      {Label: managedOnly},
	}}
	if len(watchNamespaces) > 0 {
		cacheOpts.DefaultNamespaces = map[string]cache.Config{}
		for _, ns := range watchNamespaces {
			cacheOpts.DefaultNamespaces[ns] = cache.Config{}
		}
		setupLog.Info("Watching AgentTasks only in some namespaces", "namespaces", watchNamespaces)
	}

	mgr, err := ctrl.NewManager(ctrl.GetConfigOrDie(), ctrl.Options{
		Scheme:                 scheme,
		Cache:                  cacheOpts,
		Metrics:                metricsServerOptions,
		WebhookServer:          webhookServer,
		HealthProbeBindAddress: probeAddr,
		LeaderElection:         enableLeaderElection,
		LeaderElectionID:       "bce4c00a.shawnazar.me",
		// LeaderElectionReleaseOnCancel defines if the leader should step down voluntarily
		// when the Manager ends. This requires the binary to immediately end when the
		// Manager is stopped, otherwise, this setting is unsafe. Setting this significantly
		// speeds up voluntary leader transitions as the new leader don't have to wait
		// LeaseDuration time first.
		//
		// In the default scaffold provided, the program ends immediately after
		// the manager stops, so would be fine to enable this option. However,
		// if you are doing or is intended to do any operation such as perform cleanups
		// after the manager stops then its usage might be unsafe.
		// LeaderElectionReleaseOnCancel: true,
	})
	if err != nil {
		setupLog.Error(err, "Failed to start manager")
		os.Exit(1)
	}

	taskSlots := &slots.Slots{Client: mgr.GetClient(), Reader: mgr.GetAPIReader(), Namespace: operatorNamespace}
	if err := (&controller.AgentTaskReconciler{
		Client:          mgr.GetClient(),
		Scheme:          mgr.GetScheme(),
		Slots:           taskSlots,
		Job:             jobCfg,
		WatchNamespaces: watchNamespaces,
		Recorder:        mgr.GetEventRecorder("switchyard"),
		DefaultCooldown: defaultCooldown,
	}).SetupWithManager(mgr); err != nil {
		setupLog.Error(err, "Failed to create controller", "controller", "agenttask")
		os.Exit(1)
	}
	if err := (&controller.AgentAccountReconciler{
		Client: mgr.GetClient(),
		Scheme: mgr.GetScheme(),
		Slots:  taskSlots,
	}).SetupWithManager(mgr); err != nil {
		setupLog.Error(err, "Failed to create controller", "controller", "agentaccount")
		os.Exit(1)
	}
	// +kubebuilder:scaffold:builder

	if err := mgr.AddHealthzCheck("healthz", healthz.Ping); err != nil {
		setupLog.Error(err, "Failed to set up health check")
		os.Exit(1)
	}
	if err := mgr.AddReadyzCheck("readyz", healthz.Ping); err != nil {
		setupLog.Error(err, "Failed to set up ready check")
		os.Exit(1)
	}

	setupLog.Info("Starting manager")
	if err := mgr.Start(ctrl.SetupSignalHandler()); err != nil {
		setupLog.Error(err, "Failed to run manager")
		os.Exit(1)
	}
}
