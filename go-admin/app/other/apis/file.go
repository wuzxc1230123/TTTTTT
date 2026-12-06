package apis

import (
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/go-admin-team/go-admin-core/v2/sdk/api"
	"github.com/go-admin-team/go-admin-core/v2/sdk/pkg"
	"github.com/go-admin-team/go-admin-core/v2/sdk/pkg/utils"
	"github.com/google/uuid"

	"go-admin/common/file_store"
	"go-admin/config"
)

type FileResponse struct {
	Size     int64  `json:"size"`
	Path     string `json:"path"`
	FullPath string `json:"full_path"`
	Name     string `json:"name"`
	Type     string `json:"type"`
}

const path = "static/uploadfile/"

// 上传白名单:上传入口只服务图片场景(头像/配置图),且文件会落在被
// /static 直接服务的目录里 —— 按**内容嗅探**收图片,其余(可被同源以
// text/html 渲染的 html/svg、可执行文件)一律拒绝,否则构成存储型 XSS
// 与恶意文件分发通道。校验读文件头 512 字节做 MIME 嗅探,扩展名不参与。
var allowedUploadTypes = map[string]bool{
	"image/jpeg": true,
	"image/png":  true,
	"image/gif":  true,
	"image/webp": true,
}

// ensureImage sniffs the first 512 bytes of the stored file, requires a
// whitelisted image type and removes the file otherwise. The returned error
// is user-facing.
func ensureImage(filePath string) error {
	f, err := os.Open(filePath)
	if err != nil {
		return errors.New("读取上传文件失败")
	}
	head := make([]byte, 512)
	n, _ := io.ReadFull(f, head)
	_ = f.Close()
	ct := http.DetectContentType(head)
	if n == 0 || !allowedUploadTypes[ct] {
		_ = os.Remove(filePath)
		return errors.New("仅支持上传图片(JPEG/PNG/GIF/WebP)")
	}
	return nil
}

type File struct {
	api.Api
}

// UploadFile 上传图片
// @Summary 上传图片
// @Description 获取JSON
// @Tags 公共接口
// @Accept multipart/form-data
// @Param type query string true "type" (1：单图，2：多图, 3：base64图片)
// @Param file formData file true "file"
// @Success 200 {string} string	"{"code": 200, "message": "添加成功"}"
// @Success 200 {string} string	"{"code": -1, "message": "添加失败"}"
// @Router /api/v1/public/uploadFile [post]
// @Security Bearer
func (e File) UploadFile(c *gin.Context) {
	e.MakeContext(c)
	tag, _ := c.GetPostForm("type")
	urlPrefix := fmt.Sprintf("%s://%s/", "http", c.Request.Host)

	switch tag {
	case "1": // 单图
		e.handleSingleFile(c, urlPrefix)
	case "2": // 多图
		e.handleMultipleFiles(c, urlPrefix)
	case "3": // base64
		e.handleBase64File(c, urlPrefix)
	default:
		e.handleSingleFile(c, urlPrefix)
	}
}

func (e File) handleSingleFile(c *gin.Context, urlPrefix string) {
	fileResponse, done := e.singleFile(c, FileResponse{}, urlPrefix)
	if done {
		return
	}
	e.OK(fileResponse, "上传成功")
}

func (e File) handleMultipleFiles(c *gin.Context, urlPrefix string) {
	multipartFile := e.multipleFile(c, urlPrefix)
	e.OK(multipartFile, "上传成功")
}

func (e File) handleBase64File(c *gin.Context, urlPrefix string) {
	fileResponse, done := e.baseImg(c, FileResponse{}, urlPrefix)
	if done {
		return // baseImg 已写过错误响应，不能再叠一个 OK 包（此前是双 JSON）
	}
	e.OK(fileResponse, "上传成功")
}

func (e File) baseImg(c *gin.Context, fileResponse FileResponse, urlPrefix string) (FileResponse, bool) {
	files, _ := c.GetPostForm("file")
	prefix, encoded, found := strings.Cut(files, ",")
	if !found {
		e.Error(200, errors.New("payload 须为 data:image/...;base64,<data> 形式"), "缺少 base64 数据")
		return fileResponse, true
	}
	decodedData, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		e.Error(200, err, "base64 解码失败")
		return fileResponse, true
	}
	// 内容先验后写：对解码字节直接嗅探 MIME（与 ensureImage 同一把尺子），
	// 非法载荷不落盘——此前是先写 0666 再嗅探删除，失败上传会在磁盘上
	// 短暂留一份任意内容。
	if n := len(decodedData); n == 0 || !allowedUploadTypes[http.DetectContentType(decodedData[:min(n, 512)])] {
		e.Error(200, errors.New("仅支持上传图片(JPEG/PNG/GIF/WebP)"), "仅支持上传图片(JPEG/PNG/GIF/WebP)")
		return fileResponse, true
	}
	fileName := uuid.New().String() + ".jpg"

	if err := utils.IsNotExistMkDir(path); err != nil {
		e.Error(500, errors.New(""), "初始化文件路径失败")
		return fileResponse, true
	}

	base64File := path + fileName
	if err := os.WriteFile(base64File, decodedData, 0644); err != nil {
		e.Error(500, errors.New(""), "文件保存失败")
		return fileResponse, true
	}
	typeStr := strings.Replace(strings.Replace(prefix, "data:", "", -1), ";base64", "", -1)

	fileResponse = e.buildFileResponse(base64File, urlPrefix, "", typeStr)
	source, _ := c.GetPostForm("source")

	if err := thirdUpload(source, fileName, base64File); err != nil {
		e.Error(200, err, "上传第三方失败")
		return fileResponse, true
	}

	if source != "1" {
		fileResponse.Path = "/static/uploadfile/" + fileName
		fileResponse.FullPath = "/static/uploadfile/" + fileName
	}
	return fileResponse, false
}

func (e File) multipleFile(c *gin.Context, urlPrefix string) []FileResponse {
	files := c.Request.MultipartForm.File["file"]
	source, _ := c.GetPostForm("source")
	var multipartFile []FileResponse

	for _, f := range files {
		fileName := uuid.New().String() + utils.GetExt(f.Filename)

		if err := utils.IsNotExistMkDir(path); err != nil {
			e.Error(500, errors.New(""), "初始化文件路径失败")
			continue
		}

		multipartFileName := path + fileName
		if err := c.SaveUploadedFile(f, multipartFileName); err != nil {
			continue
		}
		if err := ensureImage(multipartFileName); err != nil {
			_ = os.Remove(multipartFileName)
			continue
		}

		fileType, _ := utils.GetType(multipartFileName)
		if err := thirdUpload(source, fileName, multipartFileName); err != nil {
			e.Error(500, err, "上传第三方失败")
			continue
		}

		fileResponse := e.buildFileResponse(multipartFileName, urlPrefix, f.Filename, fileType)
		if source != "1" {
			fileResponse.Path = "/static/uploadfile/" + fileName
			fileResponse.FullPath = "/static/uploadfile/" + fileName
		}
		multipartFile = append(multipartFile, fileResponse)
	}
	return multipartFile
}

func (e File) singleFile(c *gin.Context, fileResponse FileResponse, urlPrefix string) (FileResponse, bool) {
	files, err := c.FormFile("file")
	if err != nil {
		e.Error(200, errors.New(""), "图片不能为空")
		return FileResponse{}, true
	}

	fileName := uuid.New().String() + utils.GetExt(files.Filename)
	if err := utils.IsNotExistMkDir(path); err != nil {
		e.Error(500, errors.New(""), "初始化文件路径失败")
		return FileResponse{}, true
	}

	singleFile := path + fileName
	if err := c.SaveUploadedFile(files, singleFile); err != nil {
		e.Error(500, errors.New(""), "文件保存失败")
		return FileResponse{}, true
	}
	if err := ensureImage(singleFile); err != nil {
		e.Error(200, err, err.Error())
		return FileResponse{}, true
	}

	fileType, _ := utils.GetType(singleFile)
	fileResponse = e.buildFileResponse(singleFile, urlPrefix, files.Filename, fileType)
	fileResponse.Path = "/static/uploadfile/" + fileName
	fileResponse.FullPath = "/static/uploadfile/" + fileName
	return fileResponse, false
}

func (e File) buildFileResponse(filePath, urlPrefix, fileName, fileType string) FileResponse {
	return FileResponse{
		Size:     pkg.GetFileSize(filePath),
		Path:     filePath,
		FullPath: urlPrefix + filePath,
		Name:     fileName,
		Type:     fileType,
	}
}

// thirdUpload copies the file that was already stored locally to the object
// store the request asked for. source "1", and anything unrecognised, keeps the
// local copy only.
//
// Both branches used to construct a zero-value ALiYunOSS and call UpLoad on it,
// which panicked - and the qiniu branch constructed the aliyun client, so
// source=3 never reached qiniu even in principle.
func thirdUpload(source string, name string, path string) error {
	switch source {
	case "2":
		return upload(file_store.AliYunOSS, config.ExtConfig.FileStore.AliYun, "img/"+name, path)
	case "3":
		return upload(file_store.QiNiuKodo, config.ExtConfig.FileStore.QiNiu, "img/"+name, path)
	}
	return nil
}

func upload(driver file_store.DriverType, store config.ObjectStore, name, path string) error {
	if !store.Configured() {
		return fmt.Errorf("file store %s is not configured; set it under extend.fileStore", driver)
	}
	oxs := file_store.OXS{
		Endpoint:        store.Endpoint,
		AccessKeyID:     store.AccessKeyID,
		AccessKeySecret: store.AccessKeySecret,
		BucketName:      store.BucketName,
	}
	client, err := oxs.Setup(driver)
	if err != nil {
		return err
	}
	return client.UpLoad(name, path)
}
