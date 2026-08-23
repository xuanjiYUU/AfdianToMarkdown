package afdian

import (
	"AfdianToMarkdown/config"
	"AfdianToMarkdown/utils"
	"context"
	"fmt"
	"net/url"
	"strings"
	"time"

	md "github.com/JohannesKaufmann/html-to-markdown"
	"github.com/spf13/cast"
	"github.com/tidwall/gjson"
	"golang.org/x/exp/slog"
)

// GetAuthorId 获取作者的ID
// refer: https://afdian.com/a/Alice
func GetAuthorId(cfg *config.Config, authorUrlSlug string, referer string, cookieString string) (string, error) {
	return GetAuthorIdContext(context.Background(), cfg, authorUrlSlug, referer, cookieString)
}

func GetAuthorIdContext(ctx context.Context, cfg *config.Config, authorUrlSlug string, referer string, cookieString string) (string, error) {
	apiUrl := fmt.Sprintf("%s/api/user/get-profile-by-slug?url_slug=%s", cfg.HostUrl, authorUrlSlug)
	body, err := NewRequestGetContext(ctx, cfg.Host, apiUrl, cookieString, referer)
	if err != nil {
		return "", err
	}
	authorId := gjson.GetBytes(body, "data.user.user_id").String()
	return authorId, nil
}

type CreatorPlan struct {
	CreatorID   string `json:"creator_id"`
	CreatorSlug string `json:"creator_slug"`
	CreatorName string `json:"creator_name"`
	PlanID      string `json:"plan_id"`
	Name        string `json:"name"`
	Price       string `json:"price"`
	PostCount   int64  `json:"post_count"`
}

// GetCreatorPlansContext resolves a creator URL slug and returns the active
// membership plans together with the post counts calculated by Afdian.
func GetCreatorPlansContext(ctx context.Context, cfg *config.Config, creatorSlug, cookieString string) ([]CreatorPlan, error) {
	referer := fmt.Sprintf("%s/a/%s/plan", cfg.HostUrl, creatorSlug)
	profileURL := fmt.Sprintf("%s/api/user/get-profile-by-slug?url_slug=%s", cfg.HostUrl, url.QueryEscape(creatorSlug))
	profileBody, err := NewRequestGetContext(ctx, cfg.Host, profileURL, cookieString, referer)
	if err != nil {
		return nil, err
	}
	creatorID := gjson.GetBytes(profileBody, "data.user.user_id").String()
	creatorName := gjson.GetBytes(profileBody, "data.user.name").String()
	if creatorID == "" {
		return nil, fmt.Errorf("创作者不存在或页面无法访问")
	}

	plansURL := fmt.Sprintf("%s/api/creator/get-plans?user_id=%s&album_id=&unlock_plan_ids=&diy=&affiliate_code=",
		cfg.HostUrl, url.QueryEscape(creatorID))
	plansBody, err := NewRequestGetContext(ctx, cfg.Host, plansURL, cookieString, referer)
	if err != nil {
		return nil, err
	}
	counts := gjson.GetBytes(plansBody, "data.planIdCountMap")
	plans := make([]CreatorPlan, 0)
	gjson.GetBytes(plansBody, "data.list").ForEach(func(_, value gjson.Result) bool {
		planID := value.Get("plan_id").String()
		if planID == "" || value.Get("status").Int() == 0 {
			return true
		}
		plans = append(plans, CreatorPlan{
			CreatorID: creatorID, CreatorSlug: creatorSlug, CreatorName: creatorName,
			PlanID: planID, Name: value.Get("name").String(), Price: value.Get("price").String(),
			PostCount: counts.Get(planID).Int(),
		})
		return true
	})
	return plans, nil
}

// GetCreatorPlanPostPageContext returns one newest-first page for a membership
// plan. Afdian currently caps this endpoint at five posts per response.
func GetCreatorPlanPostPageContext(ctx context.Context, cfg *config.Config, creatorSlug, creatorID, planID, cookieString, publishSN string) (posts []Post, nextPublishSN string, hasMore bool, total int64, err error) {
	referer := fmt.Sprintf("%s/a/%s", cfg.HostUrl, creatorSlug)
	apiURL := fmt.Sprintf("%s/api/post/get-list?user_id=%s&type=old&publish_sn=%s&per_page=10&group_id=&all=1&is_public=&plan_id=%s&title=&name=",
		cfg.HostUrl, url.QueryEscape(creatorID), url.QueryEscape(publishSN), url.QueryEscape(planID))
	body, err := NewRequestGetContext(ctx, cfg.Host, apiURL, cookieString, referer)
	if err != nil {
		return nil, "", false, 0, err
	}
	list := gjson.GetBytes(body, "data.list").Array()
	posts = make([]Post, 0, len(list))
	for _, value := range list {
		postID := value.Get("post_id").String()
		postURL, _ := url.JoinPath(cfg.HostUrl, "post", postID)
		title := strings.TrimSpace(value.Get("title").String())
		if title == "" {
			title = "post-" + postID
		}
		var pictures []string
		for _, picture := range value.Get("pics").Array() {
			pictures = append(pictures, picture.String())
		}
		posts = append(posts, Post{
			Name: utils.ToSafeFilename(title), Url: postURL, Pictures: pictures,
			PublishTime: time.Unix(value.Get("publish_time").Int(), 0),
		})
	}
	if len(list) > 0 {
		nextPublishSN = list[len(list)-1].Get("publish_sn").String()
	}
	hasMore = gjson.GetBytes(body, "data.has_more").Int() != 0
	total = int64(len(gjson.GetBytes(body, `data.$in_post_ids`).Array()))
	return posts, nextPublishSN, hasMore, total, nil
}

// GetMotionUrlList 获取作者的文章列表
// publish_sn获取的逻辑是第一轮请求为空，然后第二轮请求输入上一轮获取到的最后一篇文章的publish_sn，以此类推，直到获取到的publish_sn为空结束
func GetMotionUrlList(cfg *config.Config, userName string, cookieString string, prevPublishSn string) (authorArticleList []Post, nextPublishSn string, err error) {
	userReferer := fmt.Sprintf("%s/a/%s", cfg.HostUrl, userName)
	userId, err := GetAuthorId(cfg, userName, userReferer, cookieString)
	if err != nil {
		return nil, "", err
	}
	apiUrl := fmt.Sprintf("%s/api/post/get-list?user_id=%s&type=new&publish_sn=%s&per_page=10&group_id=&all=1&is_public=&plan_id=&title=&name=", cfg.HostUrl, userId, prevPublishSn)
	slog.Info("Get publish_sn apiUrl:", "url", apiUrl)

	body, err := NewRequestGet(cfg.Host, apiUrl, cookieString, userReferer)
	if err != nil {
		return nil, "", err
	}

	articleListJson := gjson.GetBytes(body, "data.list")
	articleListJson.ForEach(func(key, value gjson.Result) bool {
		articleId := value.Get("post_id").String()
		articleUrl, _ := url.JoinPath(cfg.HostUrl, "post", articleId)
		var pictures []string
		for _, result := range value.Get("pics").Array() {
			pictures = append(pictures, result.String())
		}
		publishTimeStamp := cast.ToInt64(value.Get("publish_time").String())
		publishTime := time.Unix(publishTimeStamp, 0)
		authorArticleList = append(authorArticleList, Post{
			Name:        utils.ToSafeFilename(value.Get("title").String()),
			Url:         articleUrl,
			Pictures:    pictures,
			PublishTime: publishTime,
		})
		return true
	})

	nextPublishSn = gjson.GetBytes(body, fmt.Sprintf("data.list.%d.publish_sn", len(authorArticleList)-1)).String()
	slog.Info("nextPublishSn:", "sn", nextPublishSn)
	return authorArticleList, nextPublishSn, nil
}

// GetAlbumList 获取作者的作品集列表
func GetAlbumList(cfg *config.Config, userId string, referer string, cookieString string) ([]Album, error) {
	apiUrl := fmt.Sprintf("%s/api/user/get-album-list?user_id=%s", cfg.HostUrl, userId)
	body, err := NewRequestGet(cfg.Host, apiUrl, cookieString, referer)
	if err != nil {
		return nil, err
	}
	var albumList []Album
	albumListJson := gjson.GetBytes(body, "data.list")
	albumListJson.ForEach(func(key, value gjson.Result) bool {
		albumId := value.Get("album_id").String()
		albumUrl, _ := url.JoinPath(cfg.HostUrl, "album", albumId)
		albumList = append(albumList, Album{AlbumName: value.Get("title").String(), AlbumUrl: albumUrl})
		return true
	})
	return albumList, nil
}

// AlbumInfo 作品集元信息
type AlbumInfo struct {
	AuthorUrlSlug string
	AlbumName     string
	PostCount     int64
}

// GetAlbumInfo 获取作品集元信息（作者、名称、文章数）
func GetAlbumInfo(cfg *config.Config, albumId string, cookieString string) (*AlbumInfo, error) {
	return GetAlbumInfoContext(context.Background(), cfg, albumId, cookieString)
}

func GetAlbumInfoContext(ctx context.Context, cfg *config.Config, albumId string, cookieString string) (*AlbumInfo, error) {
	apiUrl := fmt.Sprintf("%s/api/user/get-album-info?album_id=%s", cfg.HostUrl, albumId)
	referer := fmt.Sprintf("%s/album/%s", cfg.HostUrl, albumId)

	body, err := NewRequestGetContext(ctx, cfg.Host, apiUrl, cookieString, referer)
	if err != nil {
		return nil, err
	}
	return &AlbumInfo{
		AuthorUrlSlug: gjson.GetBytes(body, "data.album.user.url_slug").String(),
		AlbumName:     gjson.GetBytes(body, "data.album.title").String(),
		PostCount:     gjson.GetBytes(body, "data.album.post_count").Int(),
	}, nil
}

// GetAlbumPostPage 获取作品集的一页文章列表
func GetAlbumPostPage(cfg *config.Config, albumId string, cookieString string, lastRank int64, rankOrder string) ([]Post, error) {
	return GetAlbumPostPageContext(context.Background(), cfg, albumId, cookieString, lastRank, rankOrder)
}

func GetAlbumPostPageContext(ctx context.Context, cfg *config.Config, albumId string, cookieString string, lastRank int64, rankOrder string) ([]Post, error) {
	referer := fmt.Sprintf("%s/album/%s", cfg.HostUrl, albumId)
	apiUrl := fmt.Sprintf("%s/api/user/get-album-post?album_id=%s&lastRank=%d&rankOrder=%s&rankField=rank", cfg.HostUrl, albumId, lastRank, rankOrder)
	body, err := NewRequestGetContext(ctx, cfg.Host, apiUrl, cookieString, referer)
	if err != nil {
		return nil, err
	}

	var postList []Post
	albumPostListJson := gjson.GetBytes(body, "data.list")
	albumPostListJson.ForEach(func(key, value gjson.Result) bool {
		postId := value.Get("post_id").String()
		postUrl, _ := url.JoinPath(cfg.HostUrl, "album", albumId, postId)

		var pictures []string
		for _, result := range value.Get("pics").Array() {
			pictures = append(pictures, result.String())
		}
		publishTimeStamp := cast.ToInt64(value.Get("publish_time").String())
		publishTime := time.Unix(publishTimeStamp, 0)
		postList = append(postList, Post{
			Name:        utils.ToSafeFilename(value.Get("title").String()),
			Url:         postUrl,
			Pictures:    pictures,
			PublishTime: publishTime,
		})
		return true
	})

	return postList, nil
}

// GetPostContent 获取文章正文内容、音频和视频地址
func GetPostContent(cfg *config.Config, articleUrl string, authToken string, converter *md.Converter) (content string, audio string, video string, err error) {
	return GetPostContentContext(context.Background(), cfg, articleUrl, authToken, converter)
}

func GetPostContentContext(ctx context.Context, cfg *config.Config, articleUrl string, authToken string, converter *md.Converter) (content string, audio string, video string, err error) {
	//在album内的： https://afdian.com/api/post/get-detail?post_id={post_id}&album_id={album_id}
	//在album外的： https://afdian.com/api/post/get-detail?post_id={post_id}&album_id=
	slog.Info("articleUrl:", "url", articleUrl)
	var apiUrl string
	splitUrl := strings.Split(articleUrl, "/")
	if strings.Contains(articleUrl, "album") {
		apiUrl = fmt.Sprintf("%s/api/post/get-detail?post_id=%s&album_id=%s", cfg.HostUrl, splitUrl[len(splitUrl)-1], splitUrl[len(splitUrl)-2])
	} else {
		apiUrl = fmt.Sprintf("%s/api/post/get-detail?post_id=%s&album_id=", cfg.HostUrl, splitUrl[len(splitUrl)-1])
	}
	slog.Debug("Get article content apiUrl:", "url", apiUrl)
	body, err := NewRequestGetContext(ctx, cfg.Host, apiUrl, authToken, articleUrl)
	if err != nil {
		return "", "", "", err
	}
	articleContent := gjson.GetBytes(body, "data.post.content").String()
	slog.Debug("raw html content:", "html", articleContent)

	audio = gjson.GetBytes(body, "data.post.audio").String()
	video = gjson.GetBytes(body, "data.post.video").String()
	if audio != "" {
		slog.Debug("found audio:", "url", audio)
	}
	if video != "" {
		slog.Debug("found video:", "url", video)
	}

	markdown, err := converter.ConvertString(articleContent)
	if err != nil {
		return "", "", "", fmt.Errorf("error converting HTML to Markdown: %w", err)
	}

	return markdown, audio, video, nil
}

// GetPostComment 获取文章评论
// TODO:根据publish_sn获取全部评论
// https://afdian.com/api/comment/get-list?post_id={post_id}&publish_sn={publish_sn}&type=old&hot=
func GetPostComment(cfg *config.Config, articleUrl string, cookieString string) (commentString string, hotCommentString string, err error) {
	//https://afdian.com/api/comment/get-list?post_id={post_id}&publish_sn=&type=old&hot=1
	splitUrl := strings.Split(articleUrl, "/")
	postId := splitUrl[len(splitUrl)-1]
	apiUrl := fmt.Sprintf("%s/api/comment/get-list?post_id=%s&publish_sn=&type=old&hot=1", cfg.HostUrl, postId)
	slog.Debug("Get article comment apiUrl:", "url", apiUrl)

	body, err := NewRequestGet(cfg.Host, apiUrl, cookieString, articleUrl)
	if err != nil {
		return "", "", err
	}
	commentJson := gjson.GetBytes(body, "data.list")
	hotCommentJson := gjson.GetBytes(body, "data.hot_list")
	if hotCommentJson.Exists() {
		hotCommentString += "## 热评\n\n" + getCommentString(hotCommentJson)
	}

	commentString += "## 评论\n\n" + getCommentString(commentJson)

	return commentString, hotCommentString, nil
}

func getCommentString(commentJson gjson.Result) (commentString string) {
	i := 0
	commentJson.ForEach(func(key, value gjson.Result) bool {
		nickName := value.Get("user.name").String()
		publishTimeStamp := cast.ToInt64(value.Get("publish_time").String())
		publishTime := time.Unix(publishTimeStamp, 0).Format("2006-01-02 15:04:05")
		content := value.Get("content").String()
		replyString := ""
		replyUser := value.Get("reply_user")
		if replyUser.Exists() {
			replyUserNickName := replyUser.Get("name").String()
			replyString = fmt.Sprintf("> 回复 %s: ", replyUserNickName)
		}
		commentString += fmt.Sprintf("----\n##### <span>[%d] %s by %s</span>\n%s\n\n%s\n\n", i, publishTime, nickName, replyString, content)
		i++
		return true
	})
	return commentString
}

// GetProductList 获取作者电铺的商品列表
func GetProductList(cfg *config.Config, userName string, cookieString string, tagId string) ([]Product, error) {
	// https://afdian.com/api/creator/get-products?user_id={user_id}&page={page}&tag_id={tag_id}
	userReferer := fmt.Sprintf("%s/a/%s?tab=shop", cfg.HostUrl, userName)
	userId, err := GetAuthorId(cfg, userName, userReferer, cookieString)
	if err != nil {
		return nil, err
	}

	var allProducts []Product
	page := 1

	for {
		apiUrl := fmt.Sprintf("%s/api/creator/get-products?user_id=%s&page=%d&tag_id=%s", cfg.HostUrl, userId, page, tagId)
		body, err := NewRequestGet(cfg.Host, apiUrl, cookieString, userReferer)
		if err != nil {
			return nil, err
		}

		respData := gjson.GetBytes(body, "data")
		list := respData.Get("list").Array()
		hasMore := respData.Get("has_more").Int()
		slog.Debug("GetProductList", "page", page, "has_more", hasMore, "count", len(list))

		if len(list) == 0 {
			break
		}

		for _, item := range list {
			planId := item.Get("plan_id").String()
			updateTime := time.Unix(item.Get("update_time").Int(), 0)

			allProducts = append(allProducts, Product{
				ID:         planId,
				TagID:      tagId,
				Name:       utils.ToSafeFilename(item.Get("name").String()),
				Url:        fmt.Sprintf("%s/item/%s", cfg.HostUrl, planId),
				Pic:        item.Get("pic").String(),
				Desc:       item.Get("desc").String(),
				Price:      item.Get("price").String(),
				UpdateTime: updateTime,
			})
		}

		if respData.Get("has_more").Int() == 0 {
			break
		}

		page++
		time.Sleep(time.Millisecond * time.Duration(DelayMs))
	}

	return allProducts, nil
}
