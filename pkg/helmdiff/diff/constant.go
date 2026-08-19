// Adapted from github.com/databus23/helm-diff under the Apache-2.0 License.
// Original copyright (c) 2017 databus23.

package diff

const defaultTemplateReport = `[
{{- $global := . -}}
{{- range $idx, $entry := . -}}
{
  "api": "{{ $entry.API }}",
  "kind": "{{ $entry.Kind }}",
  "namespace": "{{ $entry.Namespace }}",
  "name": "{{ $entry.Name }}",
  "change": "{{ $entry.Change }}"
}{{ if not (last $idx  $global) }},{{ end }}
{{- end }}]`
