package api

import (
	"go-admin/app/nasub/router"

	_ "go-admin/app/nasub/worker" // 看板 writer：SetBefore 自注册启动
)

func init() {
	//注册路由 fixme 其他应用的路由，在本目录新建文件放在init方法
	AppRouters = append(AppRouters, router.InitRouter)
}
