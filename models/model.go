package models

type Movies struct {
	ID          int    `json:"id"`
	Title       string `json:"title"`
	Duration    int    `json:"duration"`
	Producer    string `json:"producer"`
	ReleaseDate string `json:"release_date"`
}

type Theatres struct {
	ID          int    `json:"id"`
	TheatreName string `json:"theatre_name"`
	Location    string `json:"address"`
}

type BookRequest struct {
	TheatreName string `json:"theatre_name"`
	ShowTime    string `json:"show_time"`
	SeatNo      int    `json:"seat_no"`
	User        string `json:"user"`
	Movie       string `json:"movie"`
}

type Users struct {
	ID       int    `json:"id"`
	Username string `json:"username"`
}

type Bookings struct {
	Booking_id  int
	Seat_number int
	Theatre_id  int
	Movie_id    int
	Show_time   string
	Booked_by   string
}
