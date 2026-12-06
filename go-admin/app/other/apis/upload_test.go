package apis

import (
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"go-admin/config"
)

// Both branches used to construct a zero-value ALiYunOSS and call UpLoad on it,
// which panicked; the qiniu branch built the aliyun client, so source=3 could
// not have reached qiniu even with credentials. Unconfigured now reports which
// store is missing.
func TestThirdUploadReportsAnUnconfiguredStore(t *testing.T) {
	previous := config.ExtConfig.FileStore
	config.ExtConfig.FileStore = config.FileStore{}
	t.Cleanup(func() { config.ExtConfig.FileStore = previous })

	for source, want := range map[string]string{"2": "AliYunOSS", "3": "QiNiuKodo"} {
		err := thirdUpload(source, "x.png", "/tmp/x.png")
		if err == nil {
			t.Errorf("source=%s: no error from an unconfigured store", source)
			continue
		}
		if !strings.Contains(err.Error(), want) {
			t.Errorf("source=%s: error names %q, want it to mention %s", source, err, want)
		}
	}
}

// source 1 and anything unrecognised keep the local copy and do nothing else.
func TestThirdUploadIgnoresLocalAndUnknownSources(t *testing.T) {
	for _, source := range []string{"", "1", "9"} {
		if err := thirdUpload(source, "x.png", "/tmp/x.png"); err != nil {
			t.Errorf("source=%q returned %v, want nil", source, err)
		}
	}
}

// baseImg used to index file2list[1] unconditionally: a payload without a
// comma (or an empty form value) panicked the request. Both malformed shapes
// must now come back as a user-facing error (done=true: the caller must not
// stack an OK envelope on top), and undecodable or non-image data must not
// reach the disk — validate-before-write, these rejections all return before
// any directory or file is touched.
func TestBaseImgRejectsMalformedPayloads(t *testing.T) {
	gin.SetMode(gin.TestMode)

	cases := map[string]string{
		"no comma":        "garbage",
		"empty value":     "",
		"bad base64":      "data:image/jpeg;base64,!!!!not-base64!!!!",
		"empty data part": "data:image/jpeg;base64,",
		// 可解码但不是图片：先验后写修复的守卫——此前它会落一份任意内容
		// 到磁盘再靠嗅探删除
		"non-image payload": "data:image/jpeg;base64," +
			base64.StdEncoding.EncodeToString([]byte("<html><body>x</body></html>")),
	}

	for name, payload := range cases {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		req := httptest.NewRequest(http.MethodPost, "/api/v1/public/uploadFile", nil)
		req.PostForm = url.Values{"file": {payload}}
		c.Request = req

		f := File{}
		f.MakeContext(c)
		got, done := f.baseImg(c, FileResponse{}, "http://localhost/")

		if !done {
			t.Errorf("%s: baseImg must report done (error envelope already written)", name)
		}
		if got != (FileResponse{}) {
			t.Errorf("%s: baseImg returned %+v, want the zero response on rejection", name, got)
		}
		if w.Body.String() == "" {
			t.Errorf("%s: baseImg wrote no error response", name)
		}
	}
}

// 成功路径：合法图片（GIF 头，内容嗅探接受）写入磁盘、响应带路径；写入
// 目录是 file.go 的 const path（static/uploadfile/），测试后清掉产物。
func TestBaseImgWritesValidImage(t *testing.T) {
	gin.SetMode(gin.TestMode)

	payload := "data:image/gif;base64," + base64.StdEncoding.EncodeToString([]byte("GIF87a\x01\x00\x01\x00\x00\x00\x00;"))
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	req := httptest.NewRequest(http.MethodPost, "/api/v1/public/uploadFile", nil)
	req.PostForm = url.Values{"file": {payload}, "source": {"1"}}
	c.Request = req

	f := File{}
	f.MakeContext(c)
	got, done := f.baseImg(c, FileResponse{}, "http://localhost/")

	if done {
		t.Fatalf("合法图片不应被拒绝, body=%s", w.Body.String())
	}
	if got.Path == "" {
		t.Fatalf("成功响应应带本地路径, 得 %+v", got)
	}
	defer os.Remove(got.Path)
	if _, err := os.Stat(got.Path); err != nil {
		t.Fatalf("图片应已写盘: %v", err)
	}
}
