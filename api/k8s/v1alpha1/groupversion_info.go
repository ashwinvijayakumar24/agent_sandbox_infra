// Package v1alpha1 holds the SandboxPool API (group sandbox.asi.dev). It
// depends only on k8s.io/api and k8s.io/apimachinery, so it is cheap to
// import.
//
// +kubebuilder:object:generate=true
// +groupName=sandbox.asi.dev
package v1alpha1

import (
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

var (
	// GroupVersion is the API group and version of these types.
	GroupVersion = schema.GroupVersion{Group: "sandbox.asi.dev", Version: "v1alpha1"}

	// SchemeBuilder registers the types with a scheme.
	SchemeBuilder = runtime.NewSchemeBuilder(addKnownTypes)

	// AddToScheme adds the types in this group-version to a scheme.
	AddToScheme = SchemeBuilder.AddToScheme
)

func addKnownTypes(s *runtime.Scheme) error {
	s.AddKnownTypes(GroupVersion, &SandboxPool{}, &SandboxPoolList{})
	metav1.AddToGroupVersion(s, GroupVersion)
	return nil
}
