# NAS 视频增量下载

部署目录中的 `afdian-media` 已固定配置 Cookie、数据目录和视频目录。只需提供作品集 URL：

```shell
./afdian-media album -u 'https://ifdian.net/album/作品集ID'
```

按日期范围下载：

```shell
./afdian-media album -u 'https://ifdian.net/album/作品集ID' --from 2025-01-01 --to 2025-12-31
```

程序会在启动时递归扫描 `_all_videos` 中的常见视频格式。文件名与文章标题匹配时直接跳过；新视频保存到同一目录。

## Web 定时管理

服务部署后访问：

```text
http://192.168.5.103:18080
```

页面支持多个相册任务，每个相册可选择不同的绝对视频目录和检查周期，并可单独暂停定时器或暂停当前正在执行的工作。所有任务的帖子缓存、运行历史和日志共用：

```text
/tmp/zfsv3/sata11/18506143416/data/afdDownload/web/afdian-web.db
```

首次执行建立完整缓存，之后只读取最新分页，遇到整页已缓存内容就停止。任务默认按标题跳过下载目录中已经存在的视频；失败项目保留并在下次执行时重试。删除任务会删除该任务的缓存和日志，但不会删除已经下载的视频。

运行日志支持按任务和日志级别筛选、分页加载，以及删除当前筛选范围内的日志。选择“全部任务”和“全部级别”后删除会清空全部页面日志。

服务管理：

```shell
sudo systemctl status afdian-web
sudo journalctl -u afdian-web -f
```
