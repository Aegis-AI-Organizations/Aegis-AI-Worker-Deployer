package deployer

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log"
	"sort"
	"strings"
	"text/template"
	"time"
	"unicode"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
)

func (a *Activities) createExternalDependencyMock(ctx context.Context, namespace, scanID string, scenarios []ExternalMockScenario) (string, error) {
	scenarios = normalizeExternalMockScenarios(scenarios)
	mockIP, err := a.createExternalMockService(ctx, namespace, scanID)
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(mockIP) == "" {
		mockIP = fallbackExternalMockIP
	}
	kubeDNSIP := a.kubeDNSIP(ctx)
	if err := a.createExternalMockConfigMap(ctx, namespace, scanID, mockIP, kubeDNSIP, scenarios); err != nil {
		return "", err
	}
	if err := a.createExternalMockTrafficConfigMap(ctx, namespace, scanID); err != nil {
		return "", err
	}
	if err := a.createExternalMockDeployment(ctx, namespace, scanID); err != nil {
		return "", err
	}
	return mockIP, nil
}

func (a *Activities) createExternalMockService(ctx context.Context, namespace, scanID string) (string, error) {
	labels := externalMockLabels(scanID)
	service := &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{
			Name:   externalMockName,
			Labels: labels,
		},
		Spec: corev1.ServiceSpec{
			Type:     corev1.ServiceTypeClusterIP,
			Selector: labels,
			Ports: []corev1.ServicePort{
				{
					Name:       "http",
					Port:       80,
					TargetPort: intstr.FromInt32(externalMockHTTPPort),
					Protocol:   corev1.ProtocolTCP,
				},
				{
					Name:       "https",
					Port:       443,
					TargetPort: intstr.FromInt32(externalMockHTTPSPort),
					Protocol:   corev1.ProtocolTCP,
				},
				{
					Name:       "dns-tcp",
					Port:       externalMockDNSPort,
					TargetPort: intstr.FromInt32(externalMockDNSPort),
					Protocol:   corev1.ProtocolTCP,
				},
				{
					Name:       "dns-udp",
					Port:       externalMockDNSPort,
					TargetPort: intstr.FromInt32(externalMockDNSPort),
					Protocol:   corev1.ProtocolUDP,
				},
			},
		},
	}

	created, err := a.k8s.CoreV1().Services(namespace).Create(ctx, service, metav1.CreateOptions{})
	if apierrors.IsAlreadyExists(err) {
		existing, getErr := a.k8s.CoreV1().Services(namespace).Get(ctx, externalMockName, metav1.GetOptions{})
		if getErr != nil {
			return "", fmt.Errorf("read external mock service %s/%s: %w", namespace, externalMockName, getErr)
		}
		log.Printf("[CreateSandbox] service %s/%s already exists", namespace, externalMockName)
		return existing.Spec.ClusterIP, nil
	}
	if err != nil {
		return "", fmt.Errorf("create external mock service %s/%s: %w", namespace, externalMockName, err)
	}
	log.Printf("[CreateSandbox] service %s/%s created for external dependency mocking", namespace, externalMockName)
	return created.Spec.ClusterIP, nil
}

func (a *Activities) createExternalMockConfigMap(ctx context.Context, namespace, scanID, mockIP, kubeDNSIP string, scenarios []ExternalMockScenario) error {
	if strings.TrimSpace(kubeDNSIP) == "" {
		kubeDNSIP = fallbackKubeDNSIP
	}
	configMap := &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{
			Name:   externalMockName,
			Labels: externalMockLabels(scanID),
		},
		Data: map[string]string{
			"Corefile":       externalMockCorefile(mockIP, kubeDNSIP),
			"default.conf":   externalMockNginxConfig(scenarios),
			"scenarios.json": externalMockScenariosJSON(scenarios),
		},
	}
	_, err := a.k8s.CoreV1().ConfigMaps(namespace).Create(ctx, configMap, metav1.CreateOptions{})
	if apierrors.IsAlreadyExists(err) {
		log.Printf("[CreateSandbox] configmap %s/%s already exists", namespace, externalMockName)
		return nil
	}
	if err != nil {
		return fmt.Errorf("create external mock configmap %s/%s: %w", namespace, externalMockName, err)
	}
	log.Printf("[CreateSandbox] configmap %s/%s created for external dependency mocking", namespace, externalMockName)
	return nil
}

func externalMockNginxConfig(scenarios []ExternalMockScenario) string {
	data := struct {
		HTTPPort  int32
		HTTPSPort int32
		Locations []externalMockLocation
	}{
		HTTPPort:  externalMockHTTPPort,
		HTTPSPort: externalMockHTTPSPort,
		Locations: externalMockLocations(scenarios),
	}
	var rendered bytes.Buffer
	if err := externalMockNginxTemplate.Execute(&rendered, data); err != nil {
		log.Printf("[CreateSandbox] failed to render external mock nginx config: %v", err)
		return externalMockFallbackNginxConfig()
	}
	return rendered.String()
}

var externalMockNginxTemplate = template.Must(template.New("external-mock-nginx").Parse(`events {}
http {
log_format aegis escape=json '{"timestamp":"$time_iso8601","host":"$host","method":"$request_method","path":"$request_uri","status":$status,"request_id":"$request_id"}';
server {
    listen {{ .HTTPPort }} default_server;
    access_log /var/log/aegis/traffic.log aegis;
{{ template "locations" .Locations }}
    location / {
        add_header Content-Type text/plain;
        return 200 '';
    }
}

server {
    listen {{ .HTTPSPort }} default_server;
    access_log /var/log/aegis/traffic.log aegis;
{{ template "locations" .Locations }}
    location / {
        add_header Content-Type text/plain;
        return 200 '';
    }
}

}

{{ define "locations" -}}
{{ range . }}
    location = {{ .Path }} {
        default_type application/json;
        content_by_lua_block {
{{- if .Host }}
            if ngx.var.host ~= {{ .Host }} then
                ngx.status = 404
                ngx.print("")
                return
            end
{{- end }}
{{- if .Method }}
            if ngx.var.request_method ~= {{ .Method }} then
                ngx.status = 405
                ngx.print("")
                return
            end
{{- end }}
{{- if .LatencySeconds }}
            ngx.sleep({{ .LatencySeconds }})
{{- end }}
{{- range .Headers }}
            ngx.header[{{ .Name }}] = {{ .Value }}
{{- end }}
            ngx.status = {{ .Status }}
            ngx.print({{ .Body }})
        }
    }
{{ end -}}
{{ end -}}
`))

func externalMockFallbackNginxConfig() string {
	return fmt.Sprintf(`events {}
http {
log_format aegis escape=json '{"timestamp":"$time_iso8601","host":"$host","method":"$request_method","path":"$request_uri","status":$status,"request_id":"$request_id"}';
server {
    listen %d default_server;
    access_log /var/log/aegis/traffic.log aegis;
    location / { return 200 ''; }
}
server {
    listen %d ssl default_server;
    access_log /var/log/aegis/traffic.log aegis;
    ssl_certificate /etc/nginx/mock-tls/tls.crt;
    ssl_certificate_key /etc/nginx/mock-tls/tls.key;
    location / { return 200 ''; }
}
}
`, externalMockHTTPPort, externalMockHTTPSPort)
}

type externalMockHeader struct {
	Name  string
	Value string
}

type externalMockLocation struct {
	Host           string
	Path           string
	Method         string
	Status         int
	Headers        []externalMockHeader
	Body           string
	LatencySeconds string
}

func externalMockLocations(scenarios []ExternalMockScenario) []externalMockLocation {
	type routeEntry struct {
		host, path, method string
		route              ExternalMockRoute
	}
	entries := []routeEntry{}
	for _, scenario := range scenarios {
		host := strings.TrimSpace(scenario.Host)
		for _, route := range scenario.Routes {
			path := strings.TrimSpace(route.Path)
			if path == "" {
				path = "/"
			}
			entries = append(entries, routeEntry{host: host, path: normalizeNginxLocationPath(path), method: strings.ToUpper(strings.TrimSpace(route.Method)), route: route})
		}
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].path > entries[j].path })
	locations := make([]externalMockLocation, 0, len(entries))
	for _, entry := range entries {
		status := entry.route.Status
		if status == 0 {
			status = 200
		}
		body := entry.route.Body
		if body == "" {
			body = "{}"
		}
		headers := make([]externalMockHeader, 0, len(entry.route.Headers))
		headerKeys := make([]string, 0, len(entry.route.Headers))
		for key := range entry.route.Headers {
			headerKeys = append(headerKeys, key)
		}
		sort.Strings(headerKeys)
		for _, key := range headerKeys {
			headers = append(headers, externalMockHeader{Name: luaQuote(kubernetesHeaderName(key)), Value: luaQuote(entry.route.Headers[key])})
		}
		locations = append(locations, externalMockLocation{
			Host:           optionalLuaQuote(entry.host),
			Path:           entry.path,
			Method:         optionalLuaQuote(entry.method),
			Status:         status,
			Headers:        headers,
			Body:           luaQuote(body),
			LatencySeconds: nginxLuaLatencySeconds(entry.route.Latency),
		})
	}
	return locations
}

func normalizeNginxLocationPath(value string) string {
	value = strings.TrimSpace(value)
	if value == "" || !strings.HasPrefix(value, "/") {
		return "/"
	}
	for _, r := range value {
		if unicode.IsControl(r) || unicode.IsSpace(r) || strings.ContainsRune("{};\\'\"`", r) {
			return "/"
		}
	}
	return value
}

func kubernetesHeaderName(value string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return "X-Mock-Header"
	}
	var builder strings.Builder
	lastHyphen := false
	for _, r := range value {
		valid := unicode.IsLetter(r) || unicode.IsDigit(r)
		switch {
		case valid:
			builder.WriteRune(r)
			lastHyphen = false
		case !lastHyphen:
			builder.WriteRune('-')
			lastHyphen = true
		}
	}
	name := strings.Trim(builder.String(), "-")
	if name == "" {
		return "X-Mock-Header"
	}
	return name
}

func optionalLuaQuote(value string) string {
	value = strings.TrimSpace(value)
	if value == "" || value == "*" {
		return ""
	}
	return luaQuote(value)
}

func luaQuote(value string) string {
	var builder strings.Builder
	builder.WriteByte('"')
	for _, b := range []byte(value) {
		switch b {
		case '\\':
			builder.WriteString("\\\\")
		case '"':
			builder.WriteString("\\\"")
		case '\n':
			builder.WriteString("\\n")
		case '\r':
			builder.WriteString("\\r")
		case '\t':
			builder.WriteString("\\t")
		default:
			if b < 0x20 || b == 0x7f {
				fmt.Fprintf(&builder, "\\%03d", b)
			} else {
				builder.WriteByte(b)
			}
		}
	}
	builder.WriteByte('"')
	return builder.String()
}

func nginxLuaLatencySeconds(value string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return ""
	}
	duration, err := time.ParseDuration(value)
	if err != nil || duration <= 0 {
		return ""
	}
	seconds := float64(duration) / float64(time.Second)
	return strings.TrimRight(strings.TrimRight(fmt.Sprintf("%.6f", seconds), "0"), ".")
}

func externalMockScenariosJSON(scenarios []ExternalMockScenario) string {
	data, err := json.MarshalIndent(normalizeExternalMockScenarios(scenarios), "", "  ")
	if err != nil {
		return "[]"
	}
	return string(data)
}

func normalizeExternalMockScenarios(scenarios []ExternalMockScenario) []ExternalMockScenario {
	if len(scenarios) > 0 {
		return scenarios
	}
	return defaultExternalMockScenarios()
}

func defaultExternalMockScenarios() []ExternalMockScenario {
	jsonHeader := map[string]string{"Content-Type": "application/json"}
	return []ExternalMockScenario{
		{
			Host: "api.stripe.com",
			Routes: []ExternalMockRoute{{
				Method:  "POST",
				Path:    "/v1/payment_intents",
				Status:  200,
				Headers: jsonHeader,
				Body:    `{"id":"pi_aegis_mock","object":"payment_intent","status":"succeeded","client_secret":"aegis-mock-secret"}`,
			}},
			Capture: true,
		},
		{
			Host: "oauth2.googleapis.com",
			Routes: []ExternalMockRoute{{
				Method:  "POST",
				Path:    "/token",
				Status:  200,
				Headers: jsonHeader,
				Body:    `{"access_token":"aegis-mock-token","token_type":"Bearer","expires_in":3600}`,
			}},
			Capture: true,
		},
		{
			Host: "accounts.google.com",
			Routes: []ExternalMockRoute{{
				Method:  "GET",
				Path:    "/.well-known/openid-configuration",
				Status:  200,
				Headers: jsonHeader,
				Body:    `{"issuer":"https://accounts.google.com","token_endpoint":"https://oauth2.googleapis.com/token","jwks_uri":"https://www.googleapis.com/oauth2/v3/certs"}`,
			}},
			Capture: true,
		},
		{
			Host: "s3.amazonaws.com",
			Routes: []ExternalMockRoute{{
				Method:  "GET",
				Path:    "/aegis-mock-bucket",
				Status:  200,
				Headers: map[string]string{"Content-Type": "application/xml"},
				Body:    `<ListBucketResult><Name>aegis-mock-bucket</Name><Contents><Key>seed/object.json</Key></Contents></ListBucketResult>`,
			}},
			Capture: true,
		},
		{
			Host: "hooks.slack.com",
			Routes: []ExternalMockRoute{{
				Method:  "POST",
				Path:    "/services/aegis/mock",
				Status:  200,
				Headers: map[string]string{"Content-Type": "text/plain"},
				Body:    "ok",
			}},
			Capture: true,
		},
		{
			Host: "api.github.com",
			Routes: []ExternalMockRoute{{
				Method:  "GET",
				Path:    "/user",
				Status:  200,
				Headers: jsonHeader,
				Body:    `{"login":"aegis-mock-user","id":1001,"type":"User"}`,
			}},
			Capture: true,
		},
	}
}

func (a *Activities) createExternalMockTrafficConfigMap(ctx context.Context, namespace, scanID string) error {
	configMap := &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{Name: externalMockTrafficConfigMapName(scanID), Labels: externalMockLabels(scanID)},
		Data:       map[string]string{"traffic.log": ""},
	}
	_, err := a.k8s.CoreV1().ConfigMaps(namespace).Create(ctx, configMap, metav1.CreateOptions{})
	if apierrors.IsAlreadyExists(err) {
		return nil
	}
	return err
}

func (a *Activities) createExternalMockDeployment(ctx context.Context, namespace, scanID string) error {
	replicas := int32(1)
	labels := externalMockLabels(scanID)
	mode := int32(420)
	runtimeClassName, rcErr := a.sandboxRuntimeClassName(ctx)
	if rcErr != nil {
		return rcErr
	}
	deployment := &appsv1.Deployment{
		ObjectMeta: metav1.ObjectMeta{
			Name:   externalMockName,
			Labels: labels,
		},
		Spec: appsv1.DeploymentSpec{
			Replicas: &replicas,
			Selector: &metav1.LabelSelector{MatchLabels: labels},
			Template: corev1.PodTemplateSpec{
				ObjectMeta: metav1.ObjectMeta{Labels: labels},
				Spec: corev1.PodSpec{
					RuntimeClassName: runtimeClassName,
					Containers: []corev1.Container{
						{
							Name:            "http",
							Image:           "openresty/openresty:1.27.1.2-alpine",
							ImagePullPolicy: corev1.PullIfNotPresent,
							Command:         []string{"/bin/sh", "-c"},
							Args:            []string{"/usr/local/openresty/bin/openresty -g 'daemon off;'"},
							Ports: []corev1.ContainerPort{{
								Name:          "http",
								ContainerPort: externalMockHTTPPort,
								Protocol:      corev1.ProtocolTCP,
							}, {
								Name:          "https",
								ContainerPort: externalMockHTTPSPort,
								Protocol:      corev1.ProtocolTCP,
							}},
							VolumeMounts: []corev1.VolumeMount{
								{
									Name:      "external-mock-config",
									MountPath: "/usr/local/openresty/nginx/conf/nginx.conf",
									SubPath:   "default.conf",
									ReadOnly:  true,
								},
								{
									Name:      "external-mock-traffic",
									MountPath: "/var/log/aegis",
								},
							},
						},
						{
							Name:            "dns",
							Image:           "coredns/coredns:1.11.3",
							ImagePullPolicy: corev1.PullIfNotPresent,
							Args:            []string{"-conf", "/etc/coredns/Corefile"},
							Ports: []corev1.ContainerPort{
								{Name: "dns-tcp", ContainerPort: externalMockDNSPort, Protocol: corev1.ProtocolTCP},
								{Name: "dns-udp", ContainerPort: externalMockDNSPort, Protocol: corev1.ProtocolUDP},
							},
							VolumeMounts: []corev1.VolumeMount{{
								Name:      "external-mock-config",
								MountPath: "/etc/coredns/Corefile",
								SubPath:   "Corefile",
								ReadOnly:  true,
							}},
						},
						{
							Name:            "traffic-capture",
							Image:           "busybox:1.36",
							ImagePullPolicy: corev1.PullIfNotPresent,
							Command:         []string{"sh", "-c"},
							Args:            []string{"mkdir -p /var/log/aegis && touch /var/log/aegis/traffic.log && tail -F /var/log/aegis/traffic.log"},
							VolumeMounts: []corev1.VolumeMount{{
								Name:      "external-mock-traffic",
								MountPath: "/var/log/aegis",
							}},
						},
					},
					Volumes: []corev1.Volume{{
						Name: "external-mock-config",
						VolumeSource: corev1.VolumeSource{
							ConfigMap: &corev1.ConfigMapVolumeSource{
								LocalObjectReference: corev1.LocalObjectReference{Name: externalMockName},
								DefaultMode:          &mode,
							},
						},
					}, {
						Name: "external-mock-traffic",
						VolumeSource: corev1.VolumeSource{
							EmptyDir: &corev1.EmptyDirVolumeSource{},
						},
					}},
				},
			},
		},
	}
	_, err := a.k8s.AppsV1().Deployments(namespace).Create(ctx, deployment, metav1.CreateOptions{})
	if apierrors.IsAlreadyExists(err) {
		log.Printf("[CreateSandbox] deployment %s/%s already exists", namespace, externalMockName)
		return nil
	}
	if err != nil {
		return fmt.Errorf("create external mock deployment %s/%s: %w", namespace, externalMockName, err)
	}
	log.Printf("[CreateSandbox] deployment %s/%s created for external dependency mocking", namespace, externalMockName)
	return nil
}

func (a *Activities) kubeDNSIP(ctx context.Context) string {
	for _, serviceName := range []string{"kube-dns", "coredns"} {
		service, err := a.k8s.CoreV1().Services("kube-system").Get(ctx, serviceName, metav1.GetOptions{})
		if err == nil && strings.TrimSpace(service.Spec.ClusterIP) != "" {
			return service.Spec.ClusterIP
		}
	}
	return fallbackKubeDNSIP
}

func externalMockCorefile(mockIP, kubeDNSIP string) string {
	return fmt.Sprintf(`cluster.local:53 {
    errors
    cache 30
    forward . %s
}
.:53 {
    errors
    template IN A . {
        match .*
        answer "{{ .Name }} 60 IN A %s"
    }
}
`, kubeDNSIP, mockIP)
}

func externalMockLabels(scanID string) map[string]string {
	return map[string]string{
		"app":                          externalMockName,
		"app.kubernetes.io/name":       externalMockName,
		"app.kubernetes.io/managed-by": "aegis-worker-deployer",
		"aegis-scan":                   scanID,
	}
}

func sandboxDNSConfig(namespace, nameserver string) *corev1.PodDNSConfig {
	return &corev1.PodDNSConfig{
		Nameservers: []string{nameserver},
		Searches: []string{
			namespace + ".svc.cluster.local",
			"svc.cluster.local",
			"cluster.local",
		},
		Options: []corev1.PodDNSConfigOption{{
			Name:  "ndots",
			Value: ptrString("5"),
		}},
	}
}
