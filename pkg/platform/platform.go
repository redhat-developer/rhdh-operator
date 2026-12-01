package platform

// Platform represents the Kubernetes platform type
type Platform struct {
	Name      string
	Extension string
}

const (
	extensionOCP = "ocp"
	extensionK8s = "k8s"
)

var (
	OpenShift  = Platform{Name: "OpenShift", Extension: extensionOCP}
	EKS        = Platform{Name: "EKS", Extension: extensionK8s}
	AKS        = Platform{Name: "AKS", Extension: extensionK8s}
	GKE        = Platform{Name: "GKE", Extension: extensionK8s}
	Kubernetes = Platform{Name: "Kubernetes", Extension: extensionK8s}
	Default    = Kubernetes
)

func (p Platform) IsOpenshift() bool {
	return p == OpenShift
}

// GetExtension returns the platform extension (e.g., "ocp" or "k8s")
func (p Platform) GetExtension() string {
	return p.Extension
}
