package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"regexp"
	"strings"
	"text/template"
	"time"

	"github.com/joho/godotenv"
)

type Weather struct {
	ID          int    `json:"id"`
	Main        string `json:"main"`
	Description string `json:"description"`
	Icon        string `json:"icon"`
}

type Current struct {
	DT        int64     `json:"dt"`
	Temp      float64   `json:"temp"`
	FeelsLike float64   `json:"feels_like"`
	DewPoint  float64   `json:"dew_point"`
	UVI       float64   `json:"uvi"`
	WindSpeed float64   `json:"wind_speed"`
	Weather   []Weather `json:"weather"`
}

type Hourly struct {
	DT        int64     `json:"dt"`
	Temp      float64   `json:"temp"`
	FeelsLike float64   `json:"feels_like"`
	DewPoint  float64   `json:"dew_point"`
	UVI       float64   `json:"uvi"`
	WindSpeed float64   `json:"wind_speed"`
	WindGust  float64   `json:"wind_gust"`
	Weather   []Weather `json:"weather"`
	Pop       float64   `json:"pop"`
}

type Temp struct {
	Day   float64 `json:"day"`
	Min   float64 `json:"min"`
	Max   float64 `json:"max"`
	Night float64 `json:"night"`
	Eve   float64 `json:"eve"`
	Morn  float64 `json:"morn"`
}

type FeelsLike struct {
	Day   float64 `json:"day"`
	Night float64 `json:"night"`
	Eve   float64 `json:"eve"`
	Morn  float64 `json:"morn"`
}

type Daily struct {
	DT        int64     `json:"dt"`
	Sunrise   int64     `json:"sunrise"`
	Sunset    int64     `json:"sunset"`
	Moonrise  int64     `json:"moonrise"`
	Moonset   int64     `json:"moonset"`
	MoonPhase float64   `json:"moon_phase"`
	Summary   string    `json:"summary"`
	Temp      Temp      `json:"temp"`
	FeelsLike FeelsLike `json:"feels_like"`
	Pressure  int       `json:"pressure"`
	Humidity  int       `json:"humidity"`
	DewPoint  float64   `json:"dew_point"`
	WindSpeed float64   `json:"wind_speed"`
	WindDeg   int       `json:"wind_deg"`
	WindGust  float64   `json:"wind_gust"`
	Weather   []Weather `json:"weather"`
	Clouds    int       `json:"clouds"`
	Pop       float64   `json:"pop"`
	UVI       float64   `json:"uvi"`
	Rain      float64   `json:"rain,omitempty"`
}

type WeatherData struct {
	Lat            float64  `json:"lat"`
	Lon            float64  `json:"lon"`
	Timezone       string   `json:"timezone"`
	TimezoneOffset int      `json:"timezone_offset"`
	Current        Current  `json:"current"`
	Hourly         []Hourly `json:"hourly"`
	Daily          []Daily  `json:"daily"`
}

func loopImageGet(imageChannel chan []byte) {
	ticker := time.NewTicker(2 * time.Minute)
	defer ticker.Stop()

	var (
		image []byte
		err   error
	)

	for {
		image, err = fetchDriveImage()
		if err == nil {
			break
		}

		fmt.Println("error getting initial image, " + err.Error())
		time.Sleep(30 * time.Second)
	}

	for {
		select {
		case <-ticker.C:
			newImage, err := fetchDriveImage()
			if err != nil {
				// keep serving the last good image rather than killing the loop
				fmt.Println("error refreshing image, " + err.Error())
				continue
			}
			image = newImage

		case imageChannel <- image:
			fmt.Println("Sent image")
		}
	}
}

// query openweather api every 15 minutes
func loopWeatherDataGet(weatherChannel chan PersistedWeather) {
	ticker := time.NewTicker(15 * time.Minute)
	defer ticker.Stop()

	var (
		persistedWeather PersistedWeather
		err              error
	)

	for {
		persistedWeather, err = getOpenWeather()
		if err == nil {
			break
		}

		fmt.Println("error getting initial weather data, " + err.Error())
		time.Sleep(30 * time.Second)
	}

	weatherChannel <- persistedWeather

	for {
		select {
		case <-ticker.C:
			persistedWeather, err = getOpenWeather()

			if err != nil {
				fmt.Println("error refreshing weather data, " + err.Error())
				continue
			}
		case weatherChannel <- persistedWeather:
			fmt.Println("Sent weather data")
		}
	}
}

type OpenWeatherResponse = http.Response

type PersistedWeather = WeatherData

func getOpenWeather() (PersistedWeather, error) {

	url := os.Getenv("FORECAST_OWA")

	if url == "" {
		// running locally
		err := godotenv.Load(".env")
		if err != nil {
			fmt.Println("error loading .env file, " + err.Error())
			return PersistedWeather{}, err
		}

		url = os.Getenv("FORECAST_OWA")
	}

	retries := 3
	resp := &http.Response{}
	err := error(nil)

	for retries > 0 {
		resp, err = http.Get(url)

		if err != nil {
			fmt.Println("error making weather request, " + err.Error())
			time.Sleep(5 * time.Second)
			retries--
			continue
		} else {
			break
		}
	}

	if resp == nil {
		fmt.Println("exceeded max retries on weather request")
		return PersistedWeather{}, err
	}

	defer resp.Body.Close()

	weatherBody, err := io.ReadAll(resp.Body)

	if err != nil {
		fmt.Println(err)
		return PersistedWeather{}, err
	}

	weatherData := WeatherData{}

	err = json.Unmarshal(weatherBody, &weatherData)

	if err != nil {
		fmt.Println(err)
		return PersistedWeather{}, err
	}

	return weatherData, nil

}

const (
	// shared Drive folder the court camera uploads into
	driveFolderID = "1pwsm-3HQ0eL70Gyk1RkSWtUWJetZxIz_"
	// last known file id, used if the folder listing can't be read
	fallbackImageID = "1DINybDM82wJ0sqVOsn2F4iWSC9UIYy_w"
)

var (
	folderEntryRe = regexp.MustCompile(`id="entry-([A-Za-z0-9_-]+)"`)
	httpClient    = &http.Client{Timeout: 30 * time.Second}
)

// The uploader sometimes replaces the image with a brand new Drive file
// (new id) instead of updating it in place, so look up whatever file is
// currently in the shared folder rather than hardcoding an id.
func currentImageID() (string, error) {
	resp, err := httpClient.Get("https://drive.google.com/embeddedfolderview?id=" + driveFolderID)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("folder listing returned status %d", resp.StatusCode)
	}

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", err
	}

	match := folderEntryRe.FindSubmatch(body)
	if match == nil {
		return "", fmt.Errorf("no files found in drive folder")
	}

	return string(match[1]), nil
}

func fetchDriveImage() ([]byte, error) {
	id, err := currentImageID()
	if err != nil {
		fmt.Println("error listing drive folder, using fallback id: " + err.Error())
		id = fallbackImageID
	}

	var lastErr error

	for retries := 3; retries > 0; retries-- {
		image, err := fetchDriveFile(id)
		if err == nil {
			return image, nil
		}

		lastErr = err
		fmt.Println("error fetching image, " + err.Error())
		time.Sleep(5 * time.Second)
	}

	return nil, fmt.Errorf("retries exceeded on image fetch: %w", lastErr)
}

func fetchDriveFile(id string) ([]byte, error) {
	resp, err := httpClient.Get("https://drive.google.com/uc?export=view&id=" + id)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("image fetch returned status %d", resp.StatusCode)
	}

	if ct := resp.Header.Get("Content-Type"); !strings.HasPrefix(ct, "image/") {
		return nil, fmt.Errorf("image fetch returned content type %q", ct)
	}

	return io.ReadAll(resp.Body)
}

func enableCors(w *http.ResponseWriter) {
	(*w).Header().Set("Access-Control-Allow-Origin", "*")
}

type WeatherPageData struct {
	Title   string
	Message string
	Weather PersistedWeather
}

func indexHandler(w http.ResponseWriter, weatherChan chan PersistedWeather) {
	tmpl, err := template.ParseFiles("templates/index.html")
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	weatherData := <-weatherChan

	// slice hourly data to only the next 10 hours, after the current hour

	weatherData.Hourly = weatherData.Hourly[1:11]

	// Create an instance of PageData with the data to be passed to the template
	data := WeatherPageData{
		Title:   "bppb",
		Weather: weatherData,
	}

	// Execute the template with the data
	err = tmpl.Execute(w, data)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
	}
}

func main() {
	fmt.Println("Hello Railway")
	imageChannel := make(chan []byte)
	weatherChannel := make(chan PersistedWeather)

	go loopWeatherDataGet(weatherChannel)
	go loopImageGet(imageChannel)

	http.Handle("/static/css/", http.StripPrefix("/static/css/", http.FileServer(http.Dir("static/css"))))

	http.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		enableCors(&w)
		indexHandler(w, weatherChannel)
	})

	http.HandleFunc("/court", func(w http.ResponseWriter, r *http.Request) {
		enableCors(&w)
		w.Header().Set("Content-Type", "image/png")
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusOK)

		_, err := w.Write(<-imageChannel)
		if err != nil {
			fmt.Println(err)
		}
	})

	port := os.Getenv("PORT")
	if port == "" {
		port = "8080"
	}
	listenPort := fmt.Sprintf(":%s", port)
	fmt.Println(listenPort)

	err := http.ListenAndServe(listenPort, nil)
	if err != nil {
		fmt.Println(err)
		return
	}
}
