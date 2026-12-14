// Package v1alpha1 contains the API of the clusterpool.operators.educates.dev
// group, version v1alpha1.
// +kubebuilder:object:generate=true
// +groupName=clusterpool.operators.educates.dev
package v1alpha1

import (
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

var (
	// GroupVersion is the group and version of this API.
	//
	// The `operators.` infix marks an operator installed beside Educates,
	// apart from Educates' own training.educates.dev and platform.educates.dev.
	GroupVersion = schema.GroupVersion{Group: "clusterpool.operators.educates.dev", Version: "v1alpha1"}

	// SchemeBuilder collects the functions that add this group-version's
	// types to a scheme. It uses apimachinery's builder, not
	// controller-runtime's deprecated one, so the API package does not
	// depend on controller-runtime.
	SchemeBuilder = runtime.NewSchemeBuilder(func(s *runtime.Scheme) error {
		metav1.AddToGroupVersion(s, GroupVersion)
		return nil
	})

	// AddToScheme adds the types of this group-version to a scheme.
	AddToScheme = SchemeBuilder.AddToScheme
)
