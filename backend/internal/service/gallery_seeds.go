package service

import "strings"

// Keep these curated cases aligned with homeCaseLibraryData.ts. Only CDN paths
// are persisted. Community identifiers use a separate gal_ namespace.
func gallerySeeds(base string) []GalleryItem {
	base = strings.TrimRight(base, "/") + "/case-library/"
	cases := []GalleryItem{
		{PublicID: "t1_kling_beasts_20s", Title: "裂空神域：海陆空三神兽史诗混战", Subtitle: "剧场版热血怪兽作画 · 三道元素光柱终极对轰", Channel: "video", Tags: []string{"动漫二次元"}, Ratio: "16:9", Model: "Kling 4.5", DurationMS: 20000, Prompt: "顶级日系剧场版热血二维怪兽动画大片，史诗级海陆空三大元素神兽在狂风暴雨的火山海岛展开天崩地裂的终极混战。0到6秒：深海蔚蓝巨鲸神兽咆哮掀起百米滔天巨浪，赤红熔岩巨兽重踏大地引发火山爆发与熔岩柱迎面轰撞。6到13秒：翡翠绿色天空巨龙破雷云俯冲而下，环绕狂风与青绿能量光环俯视战场。13到20秒：烈焰光束、冰蓝水炮、青金破坏光线三道光柱在海岛上空猛烈对撞引爆震撼冲击波。"},
		{PublicID: "t2_seedance_palace_20s", Title: "雪夜听诏：紫禁红墙玄衣皇子焚书", Subtitle: "35mm 电影胶片感 · 撑伞呈信到焚书抬眸完整叙事", Channel: "drama", Tags: []string{"影视短剧"}, Ratio: "9:16", Model: "Seedance 2.6", DurationMS: 20000, Prompt: "顶级古装权谋真人影视短剧电影质感，35mm变形宽银幕镜头，暗调青金冷暖电影布光。0到6秒：鹅毛大雪深夜紫禁红墙长廊，玄黑暗金刺绣大氅皇子撑油纸伞缓步前行。6到12秒：黑衣暗卫单膝跪呈火漆密折，皇子利落撕封展信。12到20秒：特写皇子冷笑将密信投入宫灯炭火盆，火苗映亮立体侧颜，随后缓缓抬眸直视镜头。"},
		{PublicID: "a1_kling_xianxia_45s", Title: "雨夜听剑：废柴剑修一剑破苍穹", Subtitle: "45 秒完整起承转合 · 绝境觉醒到万剑阵劈开黑云", Channel: "drama", Tags: []string{"国风仙侠", "动漫二次元"}, Ratio: "9:16", Model: "Kling 4.5", DurationMS: 45000, Prompt: "顶级国风3D玄幻漫剧史诗动作短片。0到10秒：暴雨悬崖古殿前，银发白衣少年剑客单膝跪地、残剑插石，黑衣强敌御风压境。10到22秒：古剑嗡鸣绽放青金符文，少年睁眼金光亮起，暴雨悬停静止。22到34秒：360度环绕运镜，少年凌空跃起显化万千金色虚影剑阵迎雷挥斩。34到45秒：青金弧形剑气劈开暴雨与黑云，晨曦破晓，少年收剑独立悬崖定格。"},
		{PublicID: "s3_seedance_watch_15s", Title: "极境之锋：旗舰钛金属腕表 TVC", Subtitle: "雪山极寒 → 深海破水 → 暗黑影棚三场景无缝转场", Channel: "video", Tags: []string{"电商产品"}, Ratio: "16:9", Model: "Seedance 2.6", DurationMS: 15000, Prompt: "奢华旗舰3C智能运动腕表全场景商业发布会级TVC大片。0到5秒：暴风雪山之巅探险者抬手查看拉丝钛金属腕表，冰霜掠过表盘纹丝不动。5到10秒：镜头无缝潜入深黑水面，腕表凌厉破水而出，慢动作水珠折射青金高光。10到15秒：低角度环绕切入暗黑商业影棚，腕表稳落黑曜石台面，冷白轮廓光扫过刻度定格。"},
		{PublicID: "a2_kling_cyber_30s", Title: "霓虹边界：零号机甲少女绝地突围", Subtitle: "30 秒剧场版追击战 · 机车漂移腾空光刃瞬斩无人机", Channel: "video", Tags: []string{"动漫二次元"}, Ratio: "16:9", Model: "Kling 4.5", DurationMS: 30000, Prompt: "高燃日系剧场版赛博朋克二维动漫短片。0到8秒：霓虹雨夜高架桥警报红光闪烁，机甲少女骑青白发光重机车高速疾驰，武装无人机俯冲追击。8到16秒：激光路障升起，机车压弯甩尾迸射金色火星。16到24秒：少女腾空弃车抽出荧光青色能量刃，高速连斩切碎无人机与激光节点。24到30秒：翻转落回飞驰机车冲入霓虹隧道，后视镜冷冽回眸。"},
		{PublicID: "f1_flash_catchef_20s", Title: "胖橘大厨的深夜黄金蛋炒饭", Subtitle: "爆款萌宠拟人自媒体 · 倒蛋液到猛火颠勺完整出锅", Channel: "video", Tags: []string{"自媒体爆款"}, Ratio: "9:16", Model: "Seedance 2.6 Flash", DurationMS: 20000, Prompt: "超写实萌宠拟人爆款美食短视频，真实生活化暖黄灯光与逼真猫毛细节。0到6秒：温馨复古中式小厨房，戴白色高厨师帽、系条纹围裙的胖橘猫站在小木凳上，认真将金黄蛋液倒入冒烟铁锅。6到14秒：胖橘猫熟练猛火颠勺翻炒，金黄米粒、蛋碎与翠绿葱花在火光中凌空划出弧线，锅气腾腾。14到20秒：黄金蛋炒饭盛入青花瓷碗推向镜头，胖橘歪头眨眼舔嘴。"},
		{PublicID: "s1_seedance_rooftop_25s", Title: "暴雨天台的最后一张底牌", Subtitle: "25 秒都市悬疑反转短剧 · 抛 U 盘引爆巨幕证据反杀", Channel: "drama", Tags: []string{"影视短剧"}, Ratio: "9:16", Model: "Seedance 2.6", DurationMS: 25000, Prompt: "都市悬疑商战爆款真人短剧电影级高能桥段，青橙高反差霓虹夜雨布光。0到7秒：暴雨倾盆的摩天楼天台，黑风衣男子步步紧逼向酒红大衣女子索要金属U盘。7到14秒：女子冷笑举起U盘在霓虹光下晃动。14到20秒：女子反手将U盘抛向夜空，对面摩天楼巨幅LED幕墙骤然亮起机密证据，楼下警灯划破雨幕。20到25秒：男子震惊回头，女子撑黑伞优雅转身离去。"},
		{PublicID: "s4_seedance_changan_15s", Title: "一眼千年：盛唐长安四季昼夜演化", Subtitle: "历史科普一镜到底延时 · 冬雪消融到万家灯火孔明灯", Channel: "video", Tags: []string{"自媒体爆款"}, Ratio: "16:9", Model: "Seedance 2.6", DurationMS: 15000, Prompt: "历史科普大V一镜到底时空演化视觉大片。0到5秒：航拍俯瞰白雪覆盖的盛唐长安朱雀长街与木构楼阁，晨雾静谧。5到10秒：镜头持续平稳前推，积雪瞬间消融，满城桃花盛开、坊市行人车马熙攘涌动。10到15秒：夕阳沉落入夜，万千红灯笼由近及远次第亮起，无数金色孔明灯缓缓升向星河。"},
		{PublicID: "a3_kling_train_30s", Title: "橘子海的末班车", Subtitle: "30 秒吉卜力风治愈微电影 · 冲出隧道驶入镜面落日海", Channel: "video", Tags: []string{"动漫二次元"}, Ratio: "16:9", Model: "Kling 4.5", DurationMS: 30000, Prompt: "吉卜力与新海诚融合手绘电影级治愈动画微电影。0到8秒：阴雨都市黄昏，疲惫少女独坐复古电车靠窗位。8到16秒：电车冲出漆黑隧道，橘金色夕阳照亮车厢，驶上无边际镜面水上铁轨。16到24秒：少女惊喜推开木窗，微风吹起长发与薄纱窗帘，伸手轻触金色光斑、海鸥与花瓣。24到30秒：航拍拉远，复古列车驶向星河与夕阳海平线。"},
		{PublicID: "a4_kling_folklore_20s", Title: "雾竹提灯人：中式奇幻怪谈", Subtitle: "东方美学竖屏怪谈 · 红衣纸伞少女化作万千红蝶消散", Channel: "drama", Tags: []string{"动漫二次元", "国风仙侠"}, Ratio: "9:16", Model: "Kling 4.5", DurationMS: 20000, Prompt: "中式唯美新国风奇幻怪谈动漫短片。0到6秒：深夜幽深大雾竹林石径，绯红绣金汉服衣摆与暖黄纸灯笼隐约浮现。6到13秒：红衣长发古风少女手撑油纸伞款步走出迷雾，慢镜侧身回眸。13到20秒：轻扬纸伞间身后数十盏古灯笼与幽蓝狐火依次点亮，纸伞掩面化作漫天发光红蝶飞散入竹海。"},
		{PublicID: "f2_flash_matcha_15s", Title: "一抹青绿：冷萃抹茶拿铁微距广告", Subtitle: "茶筅打沫 → 方冰落杯 → 翡翠大理石漩涡高速慢动作", Channel: "video", Tags: []string{"电商产品"}, Ratio: "9:16", Model: "Seedance 2.6 Flash", DurationMS: 15000, Prompt: "顶级商业饮品高速摄影微距广告。0到5秒：细腻翠绿抹茶粉落入白瓷茶碗，竹茶筅高速搅打出绵密翡翠茶沫。5到10秒：透明棱纹玻璃杯落入晶莹方冰与鲜奶，抹茶液倾泻碰撞激起丝滑翡翠大理石云雾漩涡与慢动作水花。10到15秒：镜头缓缓后拉，杯壁凝满冰凉水珠，阳光投下通透光斑定格。"},
		{PublicID: "f3_flash_jacket_15s", Title: "无惧风暴：冰岛黑沙滩机能冲锋衣", Subtitle: "服饰电商功能展示 · 荷叶效应防泼水微距卖点直出", Channel: "video", Tags: []string{"电商产品"}, Ratio: "9:16", Model: "Seedance 2.6 Flash", DurationMS: 15000, Prompt: "高端户外服饰商业功能实拍TVC。0到5秒：冰岛黑色火山岩沙滩，亚洲女模特身穿玄黑冰灰拼色硬壳防水冲锋衣迎风大步前行。5到10秒：镜头极速推近肩袖微距，海雨与水滴拍打科技面料瞬间凝成晶莹水珠弹开滚落，直观展示防泼水性能。10到15秒：单手拉紧防水拉链戴上立体风帽，转身远眺翻涌巨浪定格。"},
		{PublicID: "a6_kling_turtle_15s", Title: "海龟宇航员的星际启动", Subtitle: "品牌 3D 盲盒潮玩动画 · 自动开箱戴护目镜悬浮敬礼", Channel: "video", Tags: []string{"商业广告"}, Ratio: "16:9", Model: "Kling 4.5", DurationMS: 15000, Prompt: "皮克斯与顶级盲盒设计师潮玩级3D动画短片。0到5秒：极简柔光展台上科幻发光盲盒自动弹开，珠光白与薄荷青涂装的超萌宇航机甲小海龟探头张望。5到10秒：轻盈跳上展台拉下青色发光护目镜，背壳微型能源核心逐格点亮。10到15秒：迷你推进器喷出星尘微光，绕展台盘旋飞转半圈俏皮敬礼定格。"},
		{PublicID: "f4_flash_atlantis_15s", Title: "深海沉没的赛博霓虹古城", Subtitle: "超现实视觉奇观短片 · 发光珊瑚废墟与荧光蓝鲸掠过", Channel: "video", Tags: []string{"自媒体爆款"}, Ratio: "16:9", Model: "Seedance 2.6 Flash", DurationMS: 15000, Prompt: "超现实电影级深海视觉奇观氛围短片。0到5秒：幽蓝寂静深海，微光潜水员缓缓游过黑曜石断崖，前方透出青紫微光。5到10秒：越过珊瑚礁石豁然展现被巨型发光珊瑚包裹、闪烁赛博霓虹的水下沉没未来古城遗址。10到15秒：身躯泛着幽蓝星辰荧光的庞大蓝鲸优雅游过古城高塔上空，银色气泡向海面升腾。"},
	}
	for i := range cases {
		c := &cases[i]
		c.SourceType = "official"
		c.SourceID = c.PublicID
		c.Status = "published"
		c.Featured = true
		c.Author = "TTAPI"
		c.MediaType = "video"
		c.PromptPublic = true
		c.MediaURL = base + "videos/" + c.PublicID + ".mp4"
		c.PosterURL = base + "posters/" + c.PublicID + ".webp"
		c.Watermark = "dynamic_dual"
	}
	return cases
}
