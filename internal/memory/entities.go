package memory

import (
	"fmt"
	"strings"

	"github.com/chail233/gomory/internal/graph"
)

var entityTypes = []struct {
	name                              graph.EntityType
	description, examples, exclusions string
}{
	{"Person", "具有明确身份或稳定称呼的个人", "小林、老周", "他、某个人"},
	{"Organization", "有明确指代的机构或团队", "微软、星海科技、清华大学", "一家公司、他们团队"},
	{"Location", "可以明确定位的地名或地点", "杭州、西湖", "这边、附近"},
	{"Technology", "编程语言、框架或有独立名称的技术方法", "Go、React、机器学习", "学习 Go、优化代码"},
	{"Product", "有名称的软件、硬件或服务，具体产品优先归入此类", "SQLite、微信、iPhone", "一个工具、开发体验"},
	{"Project", "有独立名称的项目", "Gomory、阿波罗计划", "这个项目、后续优化"},
	{"Work", "有标题的书籍、电影、音乐或游戏等作品", "三体、星际穿越", "一本书、读书笔记"},
	{"Activity", "有稳定名称且可以反复进行的活动", "跑步、摄影、游泳", "今天去跑步、完成任务"},
	{"Food", "食物、饮品及其品类", "咖啡、奶茶、牛肉面", "吃点东西、饮食方面"},
	{"Domain", "公认的学科或专业方向", "数学、心理学、后端开发", "技术方面、运行效率"},
	{"Animal", "动物种类、品种或原文明示的宠物名字", "猫、金毛寻回犬、笨笨", "那只、养猫"},
	{"Item", "有明确通用名称的实物品类，具体品牌型号归 Product，食物归 Food", "机械键盘、自行车、钢琴", "一些东西、这款设备、iPhone 15"},
	{"Occupation", "职业或岗位名称，具体人物归 Person", "程序员、医生、产品经理", "同事、在医院上班、负责开发"},
	{"Language", "自然语言名称，编程语言归 Technology", "中文、英语、日语", "会说日语、外语能力、Go"},
}

func InEntityTypes(t graph.EntityType) bool {
	for _, def := range entityTypes {
		if def.name == t {
			return true
		}
	}
	return false
}

func GetEntityTypes() string {
	var b strings.Builder
	b.WriteString("实体类型表（type 必须逐字使用英文名称）\n")
	for _, def := range entityTypes {
		fmt.Fprintf(&b, "%s：%s。示例：%s。排除：%s。\n", def.name, def.description, def.examples, def.exclusions)
	}
	return b.String()
}
