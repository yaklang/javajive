package jarwar

import (
	"strings"
	"time"
)

type JarManifest struct {
	ManifestVersion       string
	CreatedBy             string
	BuildJdkSpec          string
	SpecificationTitle    string
	SpecificationVersion  string
	SpecificationVendor   string
	ImplementationTitle   string
	ImplementationVersion string
	ImplementationVendor  string
	AutomaticModuleName   string
	BundleDescription     string
	BundleDocURL          string
	BundleLicense         string
	BundleManifestVersion string
	BundleName            string
	BundleSCM             string
	BundleSymbolicName    string
	BundleVendor          string
	BundleVersion         string
	ExportPackage         string
	ImportPackage         string
	PrivatePackage        string
	RequireCapability     string
	BuildTime             time.Time // Added to store build time as a time.Time object
}

/*
Manifest-Version: 1.0
Created-By: Example Build Tool
Build-Jdk-Spec: 17
Specification-Title: Example Module
Specification-Version: 1.9
Specification-Vendor: Example Organization
Implementation-Title: Example Module
Implementation-Version: 1.9.16
Implementation-Vendor: Example Organization
Automatic-Module-Name: com.example.module
Bundle-Description: Example module implementation.
Bundle-DocURL: https://example.com/module/
Bundle-License: "Example";link="https://example.com/license"
Bundle-ManifestVersion: 2
Bundle-Name: Example Module
Bundle-SCM: url="https://example.com/module/",connection="scm:git:https://example.com/module.git",developer-connection="scm:git:https://example.com/module.git",tag="v1.9.16"
Bundle-SymbolicName: com.example.module
Bundle-Vendor: Example Organization
Bundle-Version: 1.9.16
Export-Package: com.example.module.api;uses:="com.example.api";version="1.9.16"
Import-Package: com.example.api;version="[1.9,2)",com.example.api.spi;version="[1.9,2)"
Private-Package: com.example.module.internal
Require-Capability: osgi.ee;filter:="(&(osgi.ee=JavaSE)(version=1.8))"
*/
func ParseJarManifest(manifestContent string) JarManifest {
	lines := strings.Split(manifestContent, "\n")
	jarManifest := &JarManifest{}

	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}

		// 查找第一个冒号的位置
		colonIndex := strings.Index(line, ":")
		if colonIndex == -1 {
			continue
		}

		key := line[:colonIndex]
		value := ""
		if len(line) > colonIndex+1 {
			value = strings.TrimSpace(line[colonIndex+1:])
		}

		switch key {
		case "Manifest-Version":
			jarManifest.ManifestVersion = value
		case "Created-By":
			jarManifest.CreatedBy = value
		case "Build-Jdk-Spec":
			jarManifest.BuildJdkSpec = value
		case "Specification-Title":
			jarManifest.SpecificationTitle = value
		case "Specification-Version":
			jarManifest.SpecificationVersion = value
		case "Specification-Vendor":
			jarManifest.SpecificationVendor = value
		case "Implementation-Title":
			jarManifest.ImplementationTitle = value
		case "Implementation-Version":
			jarManifest.ImplementationVersion = value
		case "Implementation-Vendor":
			jarManifest.ImplementationVendor = value
		case "Automatic-Module-Name":
			jarManifest.AutomaticModuleName = value
		case "Bundle-Description":
			jarManifest.BundleDescription = value
		case "Bundle-DocURL":
			jarManifest.BundleDocURL = value
		case "Bundle-License":
			jarManifest.BundleLicense = value
		case "Bundle-ManifestVersion":
			jarManifest.BundleManifestVersion = value
		case "Bundle-Name":
			jarManifest.BundleName = value
		case "Bundle-SCM":
			jarManifest.BundleSCM = value
		case "Bundle-SymbolicName":
			jarManifest.BundleSymbolicName = value
		case "Bundle-Vendor":
			jarManifest.BundleVendor = value
		case "Bundle-Version":
			jarManifest.BundleVersion = value
		case "Export-Package":
			jarManifest.ExportPackage = value
		case "Import-Package":
			jarManifest.ImportPackage = value
		case "Private-Package":
			jarManifest.PrivatePackage = value
		case "Require-Capability":
			jarManifest.RequireCapability = value
		}
	}

	return *jarManifest
}
