package rest

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/godicom-dev/godicom"
	"github.com/godicom-dev/godicom/tag"
	"github.com/godicom-dev/godicom/uid"
	"github.com/godicom-dev/gopacs/internal/archive"
)

func TestExplorerPage(t *testing.T) {
	st, err := archive.Open(filepath.Join(t.TempDir(), "data"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ohifDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(ohifDir, "index.html"), []byte("OHIF"), 0o644); err != nil {
		t.Fatal(err)
	}
	h := Handler{Store: st, System: System{Name: "gopacs"}, OHIFDir: ohifDir}.Routes()

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	if rec.Code != http.StatusFound || rec.Header().Get("Location") != "/app/patients" {
		t.Fatalf("home %d %q", rec.Code, rec.Header().Get("Location"))
	}

	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/app/patients", nil))
	if rec.Code != http.StatusOK || !bytes.Contains(rec.Body.Bytes(), []byte("All patients")) {
		t.Fatalf("patients %d %s", rec.Code, rec.Body.String())
	}
	if bytes.Contains(rec.Body.Bytes(), []byte("location.hash")) {
		t.Fatal("patient list is still a hash route")
	}

	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/app/explorer.js", nil))
	if rec.Code != http.StatusOK || !bytes.Contains(rec.Body.Bytes(), []byte("data-delete")) || !bytes.Contains(rec.Body.Bytes(), []byte("data-upload")) {
		t.Fatalf("explorer.js %d %s", rec.Code, rec.Body.String())
	}

	stored, err := st.Put(part10(t), false)
	if err != nil {
		t.Fatal(err)
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/app/studies/"+stored.StudyID, nil))
	if rec.Code != http.StatusOK || !bytes.Contains(rec.Body.Bytes(), []byte("Open OHIF viewer")) || !bytes.Contains(rec.Body.Bytes(), []byte("data-delete")) {
		t.Fatalf("study %d %s", rec.Code, rec.Body.String())
	}
	if !bytes.Contains(rec.Body.Bytes(), []byte("StudyInstanceUIDs=1.2.840.113704.1.111.7016.1342451220.40")) {
		t.Fatalf("ohif link missing: %s", rec.Body.String())
	}

	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/app/lookup?q=1.2.3.4.5.6", nil))
	if rec.Code != http.StatusOK || !bytes.Contains(rec.Body.Bytes(), []byte("/app/instances/"+stored.InstanceID)) {
		t.Fatalf("lookup %d %s", rec.Code, rec.Body.String())
	}

	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/system", nil))
	if rec.Code != http.StatusOK || !bytes.Contains(rec.Body.Bytes(), []byte(`"Name":"gopacs"`)) {
		t.Fatalf("system still json: %d %s", rec.Code, rec.Body.String())
	}
}

// A clone without ohif-dist must not advertise a viewer route that is not
// registered.
func TestStudyPageHidesViewerWithoutOHIF(t *testing.T) {
	st, err := archive.Open(filepath.Join(t.TempDir(), "data"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	h := Handler{Store: st}.Routes()

	stored, err := st.Put(part10(t), false)
	if err != nil {
		t.Fatal(err)
	}

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/app/studies/"+stored.StudyID, nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("study %d", rec.Code)
	}
	if bytes.Contains(rec.Body.Bytes(), []byte("Open OHIF viewer")) || bytes.Contains(rec.Body.Bytes(), []byte("/ohif/viewer")) {
		t.Fatalf("study advertised an unregistered viewer: %s", rec.Body.String())
	}
}

func TestOHIFConfig(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "index.html"), []byte("OHIF-INDEX"), 0o644); err != nil {
		t.Fatal(err)
	}
	st, err := archive.Open(filepath.Join(t.TempDir(), "data"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	h := Handler{Store: st, OHIFDir: dir}.Routes()

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/ohif/viewer?StudyInstanceUIDs=1.2.3", nil))
	if rec.Code != http.StatusOK || !bytes.Contains(rec.Body.Bytes(), []byte("OHIF-INDEX")) {
		t.Fatalf("viewer %d %s", rec.Code, rec.Body.String())
	}
	if rec.Header().Get("Cross-Origin-Opener-Policy") != "same-origin" {
		t.Fatalf("coop %s", rec.Header().Get("Cross-Origin-Opener-Policy"))
	}

	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/ohif/app-config.js", nil))
	if rec.Code != http.StatusOK || !bytes.Contains(rec.Body.Bytes(), []byte(`wadoRoot: "/dicom-web"`)) || !bytes.Contains(rec.Body.Bytes(), []byte(`routerBasename = "/ohif/"`)) || !bytes.Contains(rec.Body.Bytes(), []byte(`extensions = []`)) {
		t.Fatalf("config %d %s", rec.Code, rec.Body.String())
	}

	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/ohif/manifest.json", nil))
	if rec.Code != http.StatusOK || !bytes.Contains(rec.Body.Bytes(), []byte(`"name":"OHIF Viewer"`)) {
		t.Fatalf("manifest %d %s", rec.Code, rec.Body.String())
	}
}

func TestUploadAndReadBack(t *testing.T) {
	st, err := archive.Open(filepath.Join(t.TempDir(), "data"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	h := Handler{Store: st, System: System{Name: "gopacs", Version: "0.1.0", DicomAet: "GOPACS", DicomPort: 4242, HttpPort: 8042}}.Routes()
	srv := httptest.NewServer(h)
	defer srv.Close()

	raw := part10(t)
	res, err := http.Post(srv.URL+"/instances", "application/dicom", bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	body := readJSON(t, res)
	if body["Status"] != "Success" || body["ParentPatient"] != "07a6ec1c-1be5920b-18ef5358-d24441f3-10e926ea" {
		t.Fatalf("%v", body)
	}
	instance := body["ID"].(string)

	res, err = http.Get(srv.URL + "/patients")
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	decode(t, res, &ids)
	if len(ids) != 1 || ids[0] != body["ParentPatient"] {
		t.Fatalf("patients %v", ids)
	}

	res, err = http.Get(srv.URL + "/instances/" + instance + "/simplified-tags")
	if err != nil {
		t.Fatal(err)
	}
	var tags map[string]any
	decode(t, res, &tags)
	if tags["PatientID"] != "000000185" || tags["SOPInstanceUID"] != "1.2.3.4.5.6" {
		t.Fatalf("tags %v", tags)
	}

	res, err = http.Post(srv.URL+"/tools/lookup", "text/plain", bytes.NewBufferString("1.2.3.4.5.6"))
	if err != nil {
		t.Fatal(err)
	}
	var hits []map[string]string
	decode(t, res, &hits)
	if len(hits) != 1 || hits[0]["Type"] != "Instance" || hits[0]["Path"] != "/instances/"+instance {
		t.Fatalf("lookup %v", hits)
	}

	res, err = http.Post(srv.URL+"/tools/find", "application/json", bytes.NewBufferString(`{"Level":"Study","Query":{"PatientID":"000000185"},"Expand":true}`))
	if err != nil {
		t.Fatal(err)
	}
	var found []map[string]any
	decode(t, res, &found)
	if len(found) != 1 || found[0]["Type"] != "Study" {
		t.Fatalf("find %v", found)
	}

	res, err = http.Get(srv.URL + "/instances/" + instance + "/file")
	if err != nil {
		t.Fatal(err)
	}
	got, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if res.StatusCode != 200 || len(got) != len(raw) {
		t.Fatalf("file status %d len %d", res.StatusCode, len(got))
	}

	res, err = http.Post(srv.URL+"/instances", "application/dicom", bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	again := readJSON(t, res)
	if again["Status"] != "AlreadyStored" {
		t.Fatalf("second upload %v", again)
	}
}

// TestListPagination covers Orthanc's ?limit and ?offset on the list routes.
func TestListPagination(t *testing.T) {
	st, err := archive.Open(filepath.Join(t.TempDir(), "data"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	h := Handler{Store: st}.Routes()

	for i := 0; i < 3; i++ {
		raw := part10With(t, fmt.Sprintf("P%d", i), fmt.Sprintf("1.2.3.%d", i), fmt.Sprintf("1.2.3.%d.1", i), fmt.Sprintf("1.2.3.%d.1.1", i))
		if _, err := st.Put(raw, false); err != nil {
			t.Fatal(err)
		}
	}

	ids := func(query string) []string {
		t.Helper()
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/studies"+query, nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("studies%s %d %s", query, rec.Code, rec.Body.String())
		}
		var out []string
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		return out
	}

	all := ids("")
	if len(all) != 3 {
		t.Fatalf("all %v", all)
	}
	first := ids("?limit=2")
	if len(first) != 2 || first[0] != all[0] || first[1] != all[1] {
		t.Fatalf("limit %v", first)
	}
	last := ids("?offset=2")
	if len(last) != 1 || last[0] != all[2] {
		t.Fatalf("offset %v", last)
	}
}

func part10(t *testing.T) []byte {
	t.Helper()
	return part10With(t, "000000185", "1.2.840.113704.1.111.7016.1342451220.40", "1.2.3.4.5", "1.2.3.4.5.6")
}

func part10With(t *testing.T, patientID, studyUID, seriesUID, sopInstanceUID string) []byte {
	t.Helper()
	ds := godicom.NewDataset()
	for _, pair := range []struct {
		tg tag.Tag
		v  string
	}{
		{tag.PatientID, patientID},
		{tag.PatientName, "Anonymous^Unknown"},
		{tag.StudyInstanceUID, studyUID},
		{tag.SeriesInstanceUID, seriesUID},
		{tag.SOPInstanceUID, sopInstanceUID},
		{tag.SOPClassUID, string(uid.CTImageStorage)},
		{tag.Modality, "CT"},
	} {
		if err := ds.SetString(pair.tg, pair.v); err != nil {
			t.Fatal(err)
		}
	}
	fd := &godicom.FileDataset{Dataset: ds, FileMeta: godicom.NewFileMetaDataset()}
	raw, err := godicom.EncodeFile(fd, &godicom.WriteOptions{EnforceFileFormat: true})
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func readJSON(t *testing.T, res *http.Response) map[string]any {
	t.Helper()
	defer res.Body.Close()
	var out map[string]any
	if err := json.NewDecoder(res.Body).Decode(&out); err != nil {
		t.Fatal(err)
	}
	if res.StatusCode != 200 {
		t.Fatalf("status %d body %v", res.StatusCode, out)
	}
	return out
}

func decode(t *testing.T, res *http.Response, dest any) {
	t.Helper()
	defer res.Body.Close()
	if res.StatusCode != 200 {
		b, _ := io.ReadAll(res.Body)
		t.Fatalf("status %d %s", res.StatusCode, b)
	}
	if err := json.NewDecoder(res.Body).Decode(dest); err != nil {
		t.Fatal(err)
	}
}
