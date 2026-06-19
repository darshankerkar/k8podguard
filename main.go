package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"time"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"
	"k8s.io/client-go/util/homedir"
)

func main() {
	var kubeconfig *string
	var scanInterval time.Duration
	if home := homedir.HomeDir(); home != "" {
		kubeconfig = flag.String("kubeconfig", filepath.Join(home, ".kube", "config"), "(optional) absolute path to the kubeconfig file")
	} else {
		kubeconfig = flag.String("kubeconfig", "", "absolute path to the kubeconfig file")
	}
	flag.DurationVar(&scanInterval, "scan-interval", 15*time.Second, "interval between pod health checks")
	flag.Parse()
	if scanInterval <= 0 {
		fmt.Println("Error: scan-interval must be greater than zero")
		os.Exit(1)
	}

	// Use in-cluster config if running inside Kubernetes, else use kubeconfig
	config, err := rest.InClusterConfig()
	if err != nil {
		config, err = clientcmd.BuildConfigFromFlags("", *kubeconfig)
		if err != nil {
			fmt.Printf("Error building kubeconfig: %v\n", err)
			os.Exit(1)
		}
	}

	clientset, err := kubernetes.NewForConfig(config)
	if err != nil {
		fmt.Printf("Error creating clientset: %v\n", err)
		os.Exit(1)
	}

	fmt.Printf("Starting K8s AutoHeal Operator (scan interval: %s)...\n", scanInterval)

	// Check pods at the configured interval.
	ticker := time.NewTicker(scanInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ticker.C:
			checkAndHealPods(clientset)
		}
	}
}

func checkAndHealPods(clientset *kubernetes.Clientset) {
	ctx := context.TODO()
	// Get all pods in all namespaces
	pods, err := clientset.CoreV1().Pods("").List(ctx, metav1.ListOptions{})
	if err != nil {
		fmt.Printf("Error listing pods: %v\n", err)
		return
	}

	for _, pod := range pods.Items {
		if isCrashLoopBackOff(&pod) {
			fmt.Printf("[ALERT] Pod %s in namespace %s is in CrashLoopBackOff. Proceeding to heal...\n", pod.Name, pod.Namespace)
			healWorkload(ctx, clientset, &pod)
		}
	}
}

func isCrashLoopBackOff(pod *corev1.Pod) bool {
	for _, containerStatus := range pod.Status.ContainerStatuses {
		if containerStatus.State.Waiting != nil && containerStatus.State.Waiting.Reason == "CrashLoopBackOff" {
			return true
		}
	}
	return false
}

func healWorkload(ctx context.Context, clientset *kubernetes.Clientset, pod *corev1.Pod) {
	// Simple Phase 1 Auto-Heal:
	// We delete the Pod. If it belongs to a ReplicaSet/Deployment, the controller will automatically recreate it.
	fmt.Printf("[ACTION] Deleting Pod %s to force restart...\n", pod.Name)
	err := clientset.CoreV1().Pods(pod.Namespace).Delete(ctx, pod.Name, metav1.DeleteOptions{})
	if err != nil {
		fmt.Printf("Failed to delete Pod %s: %v\n", pod.Name, err)
	} else {
		fmt.Printf("[SUCCESS] Pod %s successfully deleted for restart.\n", pod.Name)
	}
}
