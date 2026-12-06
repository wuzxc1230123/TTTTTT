//go:build race

package requestlog

// raceEnabled 标记 -race 构建：插桩让 sqlite 慢 10–20 倍，吞吐断言
// （TestCatchUp200kRowsThroughACappedWindow 的 2 分钟上界）必然超时。
// race 套件里跳过该测试——数据竞争的检测目标由其余窗口协议测试覆盖。
const raceEnabled = true
